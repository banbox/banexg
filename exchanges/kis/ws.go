package kis

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// Field positions of the pushed records ('^' separated), from the official column lists.
const (
	tpCode, tpHour, tpPrice, tpVol, tpAccVol, tpSide, tpDate = 0, 1, 2, 12, 13, 21, 33
	bkCode, bkHour, bkAsk, bkBid, bkAskQty, bkBidQty         = 0, 1, 3, 13, 23, 33
	ntOrder, ntSide, ntCode, ntQty, ntPrice, ntHour          = 2, 4, 8, 9, 10, 11
	ntReject, ntFill, ntOrderQty                             = 12, 13, 16
)

// decodeFrame is the WsDecode hook. Data frames are "<0|1>|<TR id>|<record count>|<records>" ('1' means the records are
// AES encrypted); everything else is a JSON control frame, handled here: keep alive echoes, subscription results and
// the cipher keys of encrypted streams. Only data frames reach OnWsMsg.
func (e *Kis) decodeFrame(client *banexg.WsClient, raw []byte) (*banexg.WsMsg, *errs.Error) {
	if len(raw) > 1 && (raw[0] == '0' || raw[0] == '1') && raw[1] == '|' {
		parts := strings.SplitN(string(raw), "|", 4)
		if len(parts) < 4 {
			return nil, errs.NewMsg(errs.CodeWsInvalidMsg, "invalid kis data frame")
		}
		body := parts[3]
		if raw[0] == '1' {
			e.wsLock.Lock()
			c, ok := e.wsKeys[parts[1]]
			e.wsLock.Unlock()
			if !ok {
				return nil, errs.NewMsg(errs.CodeWsInvalidMsg, "no cipher key for %s", parts[1])
			}
			plain, err := aesDecrypt(c, body)
			if err != nil {
				return nil, errs.New(errs.CodeWsInvalidMsg, err)
			}
			body = plain
		}
		return &banexg.WsMsg{Event: parts[1], Text: body, Object: map[string]string{"count": parts[2]}}, nil
	}
	var ctl struct {
		Header struct {
			TrID string `json:"tr_id"`
		} `json:"header"`
		Body struct {
			RtCd   string `json:"rt_cd"`
			MsgCd  string `json:"msg_cd"`
			Msg1   string `json:"msg1"`
			Output struct {
				Iv  string `json:"iv"`
				Key string `json:"key"`
			} `json:"output"`
		} `json:"body"`
	}
	if err := json.Unmarshal(raw, &ctl); err != nil {
		return nil, errs.New(errs.CodeWsInvalidMsg, err)
	}
	switch {
	case ctl.Header.TrID == "PINGPONG":
		conns, lock := client.LockConns()
		for _, conn := range conns { // a single session per app key
			_ = client.WriteRaw(conn, raw)
		}
		lock.Unlock()
	case ctl.Body.RtCd != "" && ctl.Body.RtCd != "0":
		log.Error("kis ws request failed", zap.String("tr", ctl.Header.TrID), zap.String("code", ctl.Body.MsgCd), zap.String("msg", ctl.Body.Msg1))
	case ctl.Body.Output.Key != "":
		e.wsLock.Lock()
		e.wsKeys[ctl.Header.TrID] = wsCipher{key: ctl.Body.Output.Key, iv: ctl.Body.Output.Iv}
		e.wsLock.Unlock()
	}
	return nil, nil
}

// aesDecrypt decrypts the base64 text of an encrypted push (AES-256-CBC, PKCS7) with the key and iv of its subscription.
func aesDecrypt(c wsCipher, b64 string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher([]byte(c.key))
	if err != nil {
		return "", err
	}
	if len(c.iv) != aes.BlockSize || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return "", fmt.Errorf("invalid cipher text")
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, []byte(c.iv)).CryptBlocks(out, data)
	pad := int(out[len(out)-1])
	if pad < 1 || pad > aes.BlockSize || pad > len(out) {
		return "", fmt.Errorf("invalid padding")
	}
	return string(out[:len(out)-pad]), nil
}

func (e *Kis) subMsg(approval, trType, key string) map[string]interface{} {
	tr, trKey := banexg.ParseWsKey(key)
	return map[string]interface{}{
		"header": map[string]string{"approval_key": approval, "custtype": "P", "tr_type": trType, "content-type": "utf-8"},
		"body":   map[string]interface{}{"input": map[string]string{"tr_id": tr, "tr_key": strings.Join(trKey, ",")}},
	}
}

// subMsgs builds one (un)subscribe message per key (a message carries a single TR).
func (e *Kis) subMsgs(client *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
	approval, err := e.approvalKey(client.AccName)
	if err != nil {
		return nil, err
	}
	trType := "1"
	if method == banexg.WsUnsubscribe {
		trType = "2"
	}
	reqs := make([]interface{}, len(keys))
	for i, key := range keys {
		reqs[i] = e.subMsg(approval, trType, key)
	}
	return reqs, nil
}

func watch[T any](e *Kis, params map[string]interface{}, outName, dumpName string, keys, refs []string) (chan T, *errs.Error) {
	client, err := e.GetClient(e.GetHost(HostWs), banexg.MarketSpot, e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	if len(client.GetSubKeys(0))+len(keys) > wsMaxSubs {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "kis allows %d websocket registrations per app key", wsMaxSubs)
	}
	return banexg.Watch[T](e.Exchange, client, outName, dumpName, keys, refs, utils.SafeParams(params))
}

func (e *Kis) unwatch(params map[string]interface{}, outName string, keys, refs []string) *errs.Error {
	client, err := e.GetClient(e.GetHost(HostWs), banexg.MarketSpot, e.GetAccName(params))
	if err != nil {
		return err
	}
	return e.Unwatch(client, outName, keys, refs)
}

// marketKeys resolves symbols to the subscription keys of the TR the venue uses for the channel.
func (e *Kis) marketKeys(symbols []string, params map[string]interface{}, tr func(venue) string) ([]string, *errs.Error) {
	args := utils.SafeParams(params)
	_, v, err := e.exchangeOf(args)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(symbols))
	for i, sym := range symbols {
		m, err := e.marketOf(sym)
		if err != nil {
			return nil, err
		}
		keys[i] = banexg.WsKey(tr(v), m.ID)
	}
	return keys, nil
}

func bookTR(v venue) string  { return v.wsBook }
func tradeTR(v venue) string { return v.wsTrade }

// WatchOrderBooks streams the 10 level book; every push is a new snapshot object. limit is ignored.
func (e *Kis) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	keys, err := e.marketKeys(symbols, params, bookTR)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.OrderBook](e, params, "book", "WatchOrderBooks", keys, symbols)
}

func (e *Kis) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.marketKeys(symbols, params, bookTR)
	if err != nil {
		return err
	}
	return e.unwatch(params, "book", keys, symbols)
}

// WatchTrades streams the executions of the stocks. KIS pushes no trade id: the cumulative volume stands in for it.
func (e *Kis) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	keys, err := e.marketKeys(symbols, params, tradeTR)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, params, "trades", "WatchTrades", keys, symbols)
}

func (e *Kis) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.marketKeys(symbols, params, tradeTR)
	if err != nil {
		return err
	}
	return e.unwatch(params, "trades", keys, symbols)
}

// WatchMyTrades streams the fills of the account from the order notice stream, which is keyed by the HTS id
// (OptHtsID) and encrypted.
func (e *Kis) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	htsID, _ := acc.Data[OptHtsID].(string)
	if htsID == "" {
		htsID = utils.GetMapVal(e.Options, OptHtsID, "")
	}
	if htsID == "" {
		return nil, errs.NewMsg(errs.CodeCredsRequired, "kis order notices need the HTS id (option %s)", OptHtsID)
	}
	tr := wsNotice
	if e.Hosts.TestNet {
		tr = wsNoticeTest
	}
	return watch[*banexg.MyTrade](e, params, "mytrades", "WatchMyTrades", []string{banexg.WsKey(tr, htsID)}, []string{"account"})
}

func makeHandleWsMsg(e *Kis) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var err *errs.Error
		switch item.Event {
		case venues[exgKRX].wsTrade, venues[exgNXT].wsTrade, venues[exgSOR].wsTrade:
			err = e.handleTrades(client, item)
		case venues[exgKRX].wsBook, venues[exgNXT].wsBook, venues[exgSOR].wsBook:
			err = e.handleBooks(client, item)
		case wsNotice, wsNoticeTest:
			err = e.handleNotices(client, item)
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("tr", item.Event), zap.String("err", err.Short()))
		}
	}
}

// records splits the '^' separated fields of a push into its records (count records of equal length).
func records(item *banexg.WsMsg, minFields int) ([][]string, *errs.Error) {
	fields := strings.Split(item.Text, "^")
	var count int
	if _, err := fmt.Sscan(item.Object["count"], &count); err != nil || count < 1 || len(fields)%count != 0 {
		return nil, errs.NewMsg(errs.CodeWsInvalidMsg, "invalid record count %q for %d fields", item.Object["count"], len(fields))
	}
	size := len(fields) / count
	if size < minFields {
		return nil, errs.NewMsg(errs.CodeWsInvalidMsg, "record has %d fields, need %d", size, minFields)
	}
	res := make([][]string, count)
	for i := range res {
		res[i] = fields[i*size : (i+1)*size]
	}
	return res, nil
}

func (e *Kis) handleTrades(client *banexg.WsClient, item *banexg.WsMsg) *errs.Error {
	recs, err := records(item, tpDate+1)
	if err != nil {
		return err
	}
	today := seoulDate(e.MilliSeconds())
	for _, f := range recs {
		date := f[tpDate]
		if date == "" {
			date = today
		}
		price, amount := utils.StrToFloat(f[tpPrice]), utils.StrToFloat(f[tpVol])
		side := map[string]string{"1": banexg.OdSideBuy, "5": banexg.OdSideSell}[f[tpSide]]
		banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{
			ID: f[tpAccVol], Symbol: e.SymbolByID(f[tpCode], ""), Side: side, Amount: amount, Price: price, Cost: amount * price,
			Timestamp: seoulMS(date, f[tpHour]),
		}, true)
	}
	return nil
}

func (e *Kis) handleBooks(client *banexg.WsClient, item *banexg.WsMsg) *errs.Error {
	recs, err := records(item, bkBidQty+bookDepth)
	if err != nil {
		return err
	}
	for _, f := range recs {
		var asks, bids [][2]float64
		for i := 0; i < bookDepth; i++ {
			if p := utils.StrToFloat(f[bkAsk+i]); p > 0 {
				asks = append(asks, [2]float64{p, utils.StrToFloat(f[bkAskQty+i])})
			}
			if p := utils.StrToFloat(f[bkBid+i]); p > 0 {
				bids = append(bids, [2]float64{p, utils.StrToFloat(f[bkBidQty+i])})
			}
		}
		ts := seoulMS(seoulDate(e.MilliSeconds()), f[bkHour])
		if ts == 0 {
			ts = e.MilliSeconds()
		}
		banexg.WriteOutChan(e.Exchange, client.Prefix("book"), newBook(e.SymbolByID(f[bkCode], ""), ts, bookDepth, asks, bids), true)
	}
	return nil
}

// handleNotices turns execution notices (CNTG_YN 2) into MyTrades; order accepted, revised, cancelled and rejected
// notices are not fills. The cumulative quantity is counted from the notices seen by this session.
func (e *Kis) handleNotices(client *banexg.WsClient, item *banexg.WsMsg) *errs.Error {
	recs, err := records(item, ntOrderQty+1)
	if err != nil {
		return err
	}
	for _, f := range recs {
		if f[ntFill] != "2" || f[ntReject] == "1" {
			continue
		}
		qty, price, orderQty := utils.StrToFloat(f[ntQty]), utils.StrToFloat(f[ntPrice]), utils.StrToFloat(f[ntOrderQty])
		e.fillLock.Lock()
		cum := e.fills[f[ntOrder]] + qty
		e.fills[f[ntOrder]] = cum
		if cum >= orderQty {
			delete(e.fills, f[ntOrder])
		}
		e.fillLock.Unlock()
		side, state := banexg.OdSideBuy, banexg.OdStatusPartFilled
		if f[ntSide] == sideSellCode {
			side = banexg.OdSideSell
		}
		if cum >= orderQty {
			state = banexg.OdStatusFilled
		}
		ts := seoulMS(seoulDate(e.MilliSeconds()), f[ntHour])
		banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), &banexg.MyTrade{
			Trade: banexg.Trade{
				ID: f[ntOrder] + ":" + utils.FmtFloat(cum), Symbol: e.SymbolByID(f[ntCode], ""), Side: side, Amount: qty, Price: price,
				Cost: qty * price, Order: f[ntOrder], Timestamp: ts,
			},
			Filled: cum, State: state, Average: price,
		}, true)
	}
	return nil
}

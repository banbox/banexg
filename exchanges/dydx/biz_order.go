package dydx

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/shopspring/decimal"
)

// txState serializes the transactions of one address and tracks its account number and sequence.
type txState struct {
	lock     sync.Mutex
	loaded   bool
	number   uint64
	seq      uint64 // next sequence for stateful transactions as far as known
	lastSend time.Time
}

// sentOrder remembers what is needed to cancel an order placed by this process.
type sentOrder struct {
	clientID, flags, clobPairID, subaccount uint32
	goodTilTime                             uint32
}

// fillSums accumulates the filled size per order from websocket fills.
type fillSums struct {
	lock sync.Mutex
	sum  map[string]float64
}

func (f *fillSums) add(orderID string, size float64) float64 {
	f.lock.Lock()
	defer f.lock.Unlock()
	if f.sum == nil {
		f.sum = map[string]float64{}
	}
	f.sum[orderID] += size
	return f.sum[orderID]
}

func (f *fillSums) drop(orderID string) {
	f.lock.Lock()
	delete(f.sum, orderID)
	f.lock.Unlock()
}

var uuidNamespace = func() [16]byte {
	var ns [16]byte
	raw, _ := hex.DecodeString(strings.ReplaceAll(namespaceUUID, "-", ""))
	copy(ns[:], raw)
	return ns
}()

// uuid5 is the name based (SHA-1) UUID of the namespace the Indexer uses for subaccount and order ids.
func uuid5(name string) string {
	h := sha1.New()
	h.Write(uuidNamespace[:])
	h.Write([]byte(name))
	b := h.Sum(nil)[:16]
	b[6] = b[6]&0x0f | 0x50
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// orderUUID is the id the Indexer gives an order: uuid5(uuid5(owner-subaccount)-clientId-clobPairId-orderFlags).
func orderUUID(id *orderID) string {
	sub := uuid5(id.Owner + "-" + strconv.Itoa(int(id.Subaccount)))
	return uuid5(fmt.Sprintf("%s-%d-%d-%d", sub, id.ClientID, id.ClobPairID, id.Flags))
}

// quantumsOf converts a base size to quantums: size * 10^-atomicResolution rounded down to a multiple of stepBaseQuantums
// (exact decimal arithmetic; the official clients use floats, which lose a step for sizes like 0.29).
func quantumsOf(m *banexg.Market, size float64) (uint64, error) {
	atomic, step := int32(infoNum(m, "atomicResolution")), int64(infoNum(m, "stepBaseQuantums"))
	if step <= 0 {
		return 0, fmt.Errorf("market %s has no stepBaseQuantums", m.Symbol)
	}
	return floorToStep(decimal.NewFromFloat(size).Shift(-atomic), step, "amount")
}

// subticksOf converts a price to subticks: price * 10^(atomicResolution - quantumConversionExponent + 6) rounded down
// to a multiple of subticksPerTick.
func subticksOf(m *banexg.Market, price float64) (uint64, error) {
	atomic, qce, per := int32(infoNum(m, "atomicResolution")), int32(infoNum(m, "quantumConversionExponent")), int64(infoNum(m, "subticksPerTick"))
	if per <= 0 {
		return 0, fmt.Errorf("market %s has no subticksPerTick", m.Symbol)
	}
	return floorToStep(decimal.NewFromFloat(price).Shift(atomic-qce+6), per, "price")
}

func floorToStep(v decimal.Decimal, step int64, what string) (uint64, error) {
	n := v.Div(decimal.NewFromInt(step)).Floor().BigInt()
	n.Mul(n, big.NewInt(step))
	if n.Sign() <= 0 || !n.IsUint64() {
		return 0, fmt.Errorf("%s %s is below the minimum step or too large", what, v.String())
	}
	return n.Uint64(), nil
}

// orderSpec is a validated order with the chain values it was built from.
type orderSpec struct {
	msg   placeOrder
	sent  sentOrder
	uuid  string
	price float64
	tif   string
}

// newOrderSpec builds MsgPlaceOrder of a CreateOrder call. height is the latest block height, nowSec the clock.
func (e *Dydx) newOrderSpec(id *ident, sub int, m *banexg.Market, odType, side string, amount, price float64,
	args map[string]interface{}, height, nowSec int64, oracle func() (float64, *errs.Error)) (*orderSpec, *errs.Error) {
	isBuy := strings.EqualFold(side, banexg.OdSideBuy)
	if !isBuy && !strings.EqualFold(side, banexg.OdSideSell) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	isMarket := odType == banexg.OdTypeMarket
	if !isMarket && odType != banexg.OdTypeLimit {
		return nil, errs.NewMsg(errs.CodeNotSupport, "dydx supports market/limit orders, got: %s", odType)
	}
	if err := banexg.RejectRenamed(args, "goodTilSeconds", banexg.ParamGoodTillDate); err != nil {
		return nil, err
	}
	_, hasSlippage := args[banexg.ParamSlippage]
	// conditional orders are not supported by this adapter: the trigger options are NotSupport
	opts, perr := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly|
		banexg.OrdSlippage|banexg.OrdGTD)
	if perr != nil {
		return nil, perr
	}
	tif, postOnly := opts.TimeInForce, opts.PostOnly
	switch tif {
	case "", banexg.TimeInForceGTC:
		tif = banexg.TimeInForceGTC
	case banexg.TimeInForceIOC, banexg.TimeInForceFOK:
	default:
		return nil, errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce for dydx (GTC/IOC/FOK/PO): %s", tif)
	}
	if isMarket {
		tif = banexg.TimeInForceIOC
		if postOnly {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be post only")
		}
	}
	if postOnly && tif != banexg.TimeInForceGTC {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "post only orders must be GTC")
	}
	shortTerm := isMarket || tif != banexg.TimeInForceGTC || utils.PopMapVal(args, ParamShortTerm, false)
	if isMarket && price <= 0 { // the chain wants a worst acceptable price: oracle price +- slippage
		op, err := oracle()
		if err != nil {
			return nil, err
		}
		slip := defSlippage
		if hasSlippage {
			slip = opts.Slippage
		}
		if isBuy {
			price = op * (1 + slip)
		} else {
			price = op * (1 - slip)
		}
	}
	if price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "limit order requires a positive price")
	}
	price, perr = e.PrecPrice(m, price)
	if perr != nil {
		return nil, perr
	}
	quantums, err := quantumsOf(m, amount)
	if err != nil {
		return nil, errs.New(errs.CodePrecisionViolation, err)
	}
	subticks, err := subticksOf(m, price)
	if err != nil {
		return nil, errs.New(errs.CodePrecisionViolation, err)
	}
	clientID, perr := clientIDOf(opts.ClientOrderID)
	if perr != nil {
		return nil, perr
	}
	spec := &orderSpec{price: price, tif: tif}
	oid := orderID{Owner: id.address, Subaccount: uint32(sub), ClientID: clientID, ClobPairID: uint32(infoNum(m, "clobPairId"))}
	o := &spec.msg
	*o = placeOrder{ID: oid, Quantums: quantums, Subticks: subticks, ReduceOnly: opts.ReduceOnly}
	o.Side = sideSell
	if isBuy {
		o.Side = sideBuy
	}
	switch {
	case postOnly:
		o.TimeInForce = tifPostOnly
		spec.tif = banexg.TimeInForcePO
	case tif == banexg.TimeInForceIOC:
		o.TimeInForce = tifIOC
	case tif == banexg.TimeInForceFOK:
		o.TimeInForce = tifFOK
	}
	if isMarket {
		o.ClientMetadata = 1 // marks the order as MARKET for the Indexer and the frontend (v4-client-js calculateClientMetadata)
	}
	if shortTerm {
		if opts.GoodTillDate > 0 {
			return nil, errs.NewMsg(errs.CodeNotSupport, "short-term orders expire by block: use %s", ParamGoodTilBlock)
		}
		o.ID.Flags = flagShortTerm
		o.GoodTilBlock = uint32(utils.PopMapVal(args, ParamGoodTilBlock, int64(height+shortBlockFwd)))
	} else {
		secs := int64(defGoodTilSecs)
		if opts.GoodTillDate > 0 {
			secs = opts.GoodTillDate/1000 - nowSec
		}
		if secs <= 0 || secs > maxGoodTilSecs {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s must be within %d seconds ahead", banexg.ParamGoodTillDate, maxGoodTilSecs)
		}
		o.ID.Flags = flagLongTerm
		o.GoodTilTime = uint32(nowSec + secs)
	}
	spec.uuid = orderUUID(&o.ID)
	spec.sent = sentOrder{clientID: clientID, flags: o.ID.Flags, clobPairID: o.ID.ClobPairID, subaccount: uint32(sub), goodTilTime: o.GoodTilTime}
	return spec, nil
}

// clientIDOf parses a client order id (a uint32 as text) or draws a random one.
func clientIDOf(text string) (uint32, *errs.Error) {
	if text == "" {
		return rand.Uint32N(math.MaxUint32-1) + 1, nil
	}
	v, err := strconv.ParseUint(text, 10, 32)
	if err != nil || v == 0 {
		return 0, errs.NewMsg(errs.CodeParamInvalid, "dydx clientOrderId must be an integer in [1, 4294967295], got %q", text)
	}
	return uint32(v), nil
}

func (e *Dydx) chainID() string {
	if id := utils.GetMapVal(e.Options, OptChainId, ""); id != "" {
		return id
	}
	if utils.GetMapVal(e.Options, banexg.OptEnv, "") == "test" {
		return chainTestnet
	}
	return chainMainnet
}

// signer returns the identity of a trading call: it must hold the private key.
func (e *Dydx) signer(args map[string]interface{}) (*ident, int, *errs.Error) {
	id, sub, err := e.acctQuery(args)
	if err != nil {
		return nil, 0, err
	}
	if id.key == nil {
		return nil, 0, errs.NewMsg(errs.CodeCredsRequired, "account %s is read-only: trading needs the Secret", id.name)
	}
	if err = e.CheckRiskyAllowed(e.Apis[MethodBroadcast], id.name); err != nil {
		return nil, 0, err
	}
	return id, sub, nil
}

func (e *Dydx) latestHeight() (int64, *errs.Error) {
	var b latestBlock
	if err := e.get(MethodLatest, nil, &b); err != nil {
		return 0, err
	}
	h, err := strconv.ParseInt(string(b.Block.Header.Height), 10, 64)
	if err != nil || h <= 0 {
		return 0, errs.NewMsg(errs.CodeInvalidResponse, "invalid latest block height %q", b.Block.Header.Height)
	}
	return h, nil
}

// CreateOrder places a market or limit order (see readme for the short-term / long-term choice). The call returns once
// the node accepted the transaction (CheckTx); the order reaches the book with the next block, so the returned order is
// "open" with no fills. Use the returned ID (the Indexer uuid) with FetchOrder and CancelOrder.
func (e *Dydx) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	id, sub, err := e.signer(args)
	if err != nil {
		return nil, err
	}
	height, err := e.latestHeight()
	if err != nil {
		return nil, err
	}
	oracle := func() (float64, *errs.Error) {
		rows, err := e.fetchPerpMarkets(m.ID)
		if err != nil || len(rows) == 0 {
			return 0, errs.NewMsg(errs.CodeDataNotFound, "no oracle price for %s", m.ID)
		}
		return float64(rows[0].item.OraclePrice), nil
	}
	spec, err := e.newOrderSpec(id, sub, m, odType, side, amount, price, args, height, e.VenueMilliSeconds()/1000, oracle)
	if err != nil {
		return nil, err
	}
	send.Mark(strconv.FormatUint(uint64(spec.sent.clientID), 10))
	hash, err := e.sendTx(id, spec.msg.ID.Flags != flagShortTerm, spec.msg.msg())
	if err != nil {
		return nil, err
	}
	e.orders.Store(spec.uuid, &spec.sent)
	info := banexg.InfoOf(map[string]interface{}{"txhash": hash, "clientId": spec.sent.clientID, "orderFlags": spec.sent.flags})
	now := e.MilliSeconds()
	return &banexg.Order{
		Info: info, ID: spec.uuid, ClientOrderID: strconv.FormatUint(uint64(spec.sent.clientID), 10), Symbol: m.Symbol, Status: banexg.OdStatusOpen,
		Type: odType, TimeInForce: spec.tif, PositionSide: banexg.PosSideBoth, Side: strings.ToLower(side), Price: spec.price, Amount: amount,
		Remaining: amount, ReduceOnly: spec.msg.ReduceOnly, PostOnly: spec.msg.TimeInForce == tifPostOnly, Timestamp: now, LastUpdateTimestamp: now,
	}, nil
}

// CancelOrder cancels an order by its Indexer uuid. Orders placed by this process are known locally; others are looked
// up in the Indexer. params: banexg.ParamClientOrderId + ParamOrderFlags address an order by client id (flags default
// to 64, long-term), ParamGoodTilBlock / banexg.ParamGoodTillDate bound the cancel message. The result carries the tx hash.
func (e *Dydx) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	e.HurryClock() // never wait for a clock measurement to cancel
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	ident, sub, err := e.signer(args)
	if err != nil {
		return nil, err
	}
	target, err := e.cancelTarget(ident, sub, id, symbol, args)
	if err != nil {
		return nil, err
	}
	c := &cancelOrder{ID: orderID{Owner: ident.address, Subaccount: target.subaccount, ClientID: target.clientID, Flags: target.flags, ClobPairID: target.clobPairID}}
	if c.ID.Flags == flagShortTerm {
		height, err := e.latestHeight()
		if err != nil {
			return nil, err
		}
		c.GoodTilBlock = uint32(utils.PopMapVal(args, ParamGoodTilBlock, int64(height+shortBlockFwd)))
	} else {
		until := utils.PopMapVal(args, banexg.ParamGoodTillDate, int64(0)) / 1000
		if until <= 0 {
			until = e.VenueMilliSeconds()/1000 + defGoodTilSecs
		}
		c.GoodTilTime = max(uint32(until), target.goodTilTime)
	}
	hash, err := e.sendTx(ident, c.ID.Flags != flagShortTerm, c.msg())
	if err != nil {
		return nil, err
	}
	return &banexg.Order{ID: orderUUID(&c.ID), ClientOrderID: strconv.FormatUint(uint64(target.clientID), 10), Symbol: e.SymbolByID(symbolID(e, target.clobPairID), ""),
		Status: banexg.OdStatusCanceling, Info: banexg.InfoOf(map[string]interface{}{"txhash": hash}), Timestamp: e.MilliSeconds()}, nil
}

// symbolID finds the market ticker of a clob pair id.
func symbolID(e *Dydx, clobPairID uint32) string {
	for _, m := range e.GetMarkets() {
		if uint32(infoNum(m, "clobPairId")) == clobPairID {
			return m.ID
		}
	}
	return ""
}

func (e *Dydx) cancelTarget(id *ident, sub int, odID, symbol string, args map[string]interface{}) (*sentOrder, *errs.Error) {
	if v, ok := e.orders.Load(odID); ok {
		return v.(*sentOrder), nil
	}
	if cid := utils.PopMapVal(args, banexg.ParamClientOrderId, ""); cid != "" {
		client, err := strconv.ParseUint(cid, 10, 32)
		if err != nil {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid clientOrderId %q", cid)
		}
		m, err2 := e.GetMarket(symbol)
		if err2 != nil {
			return nil, err2
		}
		return &sentOrder{clientID: uint32(client), flags: uint32(utils.PopMapVal(args, ParamOrderFlags, int64(flagLongTerm))),
			clobPairID: uint32(infoNum(m, "clobPairId")), subaccount: uint32(sub)}, nil
	}
	raw, _, err := e.fetchOrderRaw(odID)
	if err != nil {
		return nil, err
	}
	client, _ := strconv.ParseUint(string(raw.ClientID), 10, 32)
	flags, _ := strconv.ParseUint(string(raw.OrderFlags), 10, 32)
	clob, _ := strconv.ParseUint(string(raw.ClobPairID), 10, 32)
	t := &sentOrder{clientID: uint32(client), flags: uint32(flags), clobPairID: uint32(clob), subaccount: uint32(raw.SubaccountNumber)}
	if ms := utils.ParseTimeMs(raw.GoodTilBlockTime); ms > 0 {
		t.goodTilTime = uint32(ms / 1000)
	}
	return t, nil
}

var seqExpected = regexp.MustCompile(`expected (\d+)`)

// sendTx signs the message and broadcasts it (BROADCAST_MODE_SYNC: returns after CheckTx). Stateful transactions
// (long-term orders and their cancels) consume an account sequence; short-term ones ignore it on chain, so the cached
// one is used without a round trip. A sequence mismatch is retried once with the sequence the node expects.
func (e *Dydx) sendTx(id *ident, stateful bool, msg []byte) (string, *errs.Error) {
	v, _ := e.txLocks.LoadOrStore(id.address, &txState{})
	st := v.(*txState)
	st.lock.Lock()
	defer st.lock.Unlock()
	if !st.loaded || stateful && time.Since(st.lastSend) > 15*time.Second {
		if err := e.loadAccount(id.address, st); err != nil {
			return "", err
		}
	}
	for try := 0; ; try++ {
		tx := buildTx(id.key, &txParams{ChainID: e.chainID(), AccountNumber: st.number, Sequence: st.seq}, msg)
		text, err := e.CallApi(MethodBroadcast, MethodBroadcast, map[string]interface{}{
			"tx_bytes": base64.StdEncoding.EncodeToString(tx), "mode": "BROADCAST_MODE_SYNC", banexg.ParamAccount: id.name})
		if err != nil {
			return "", err
		}
		var rsp broadcastResp
		if err = utils.UnmarshalTo([]byte(text), &rsp); err != nil {
			return "", err
		}
		r := &rsp.TxResponse
		if r.Code == 0 {
			if stateful {
				st.seq++
				st.lastSend = time.Now()
			}
			return r.TxHash, nil
		}
		if try == 0 && seqMismatch(r.RawLog) {
			if mt := seqExpected.FindStringSubmatch(r.RawLog); mt != nil {
				st.seq, _ = strconv.ParseUint(mt[1], 10, 64)
				continue
			}
		}
		st.loaded = false
		return "", txError(r.Codespace, r.Code, r.RawLog)
	}
}

// loadAccount reads the account number and the committed sequence from the node. The sequence of transactions still in
// the mempool is kept when a stateful transaction was sent a moment ago.
func (e *Dydx) loadAccount(address string, st *txState) *errs.Error {
	var info accountInfo
	if err := e.get(MethodAccount, map[string]interface{}{"address": address}, &info); err != nil {
		return err
	}
	num, err1 := strconv.ParseUint(string(info.Info.AccountNumber), 10, 64)
	seq, err2 := strconv.ParseUint(string(info.Info.Sequence), 10, 64)
	if err1 != nil || err2 != nil {
		return errs.NewMsg(errs.CodeInvalidResponse, "invalid account_info of %s", address)
	}
	st.number, st.loaded = num, true
	if seq > st.seq || time.Since(st.lastSend) > 15*time.Second {
		st.seq = seq
	}
	return nil
}

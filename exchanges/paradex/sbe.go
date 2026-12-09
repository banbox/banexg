package paradex

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

/*
The public channels (and for most accounts the private ones) are delivered as Simple Binary Encoding frames
(schema 1, see paradex_1_0.xml of paradex-py): an 8 byte header (blockLength, templateId, schemaId, version as
little endian uint16) and the fixed block, then repeating groups and length prefixed strings. Control messages
and the remaining private channels are JSON text.

decodeWsFrame turns every frame into the JSON the API sends for the same channel,
	{"params": {"channel": "<channel>.<market>", "data": {...}}}
using the REST wire types of types.go, so one handler serves both encodings. Readers must use the block length
of the header: a frame of an older schema version has a shorter block and fewer trailing strings.
*/

const (
	sbeSchemaID      = 1
	sbeSchemaVersion = 3 // served by prod and testnet; fields appended since 1:2 are optional in a frame
	sbeHeaderLen     = 8

	tplTrade    = 1
	tplBook     = 3
	tplOrder    = 20
	tplFill     = 21
	tplPosition = 22

	sbeNull = int64(-1 << 63)
)

var (
	sbeSides  = map[uint8]string{1: "BUY", 2: "SELL"}
	sbeStatus = map[uint8]string{1: "NEW", 2: "UNTRIGGERED", 3: "OPEN", 4: "CLOSED"}
	sbeTypes  = map[uint8]string{1: "LIMIT", 2: "MARKET", 3: "STOP_LIMIT", 4: "STOP_MARKET", 5: "TAKE_PROFIT_LIMIT",
		6: "TAKE_PROFIT_MARKET", 7: "STOP_LOSS_LIMIT", 8: "STOP_LOSS_MARKET"}
	sbeInstr    = map[uint8]string{1: "GTC", 2: "IOC", 3: "POST_ONLY", 4: "RPI"}
	sbeFillType = map[uint8]string{1: "FILL", 2: "LIQUIDATION", 3: "UNWIND_TRANSFER", 4: "SETTLE_MARKET", 5: "RPI", 6: "BLOCK_TRADE"}
	sbeLiq      = map[uint8]string{1: "MAKER", 2: "TAKER"}
	sbePosState = map[uint8]string{1: "OPEN", 2: "CLOSED"}
)

var errSbeTruncated = errors.New("truncated sbe frame")

// sbeReader reads little endian fields with bounds checks; the first failure sticks in err.
type sbeReader struct {
	b   []byte
	off int
	err error
}

func (r *sbeReader) take(n int) []byte {
	if r.err != nil || n < 0 || r.off+n > len(r.b) {
		r.err = errSbeTruncated
		return make([]byte, max(n, 0))
	}
	res := r.b[r.off : r.off+n]
	r.off += n
	return res
}

func (r *sbeReader) u8() uint8   { return r.take(1)[0] }
func (r *sbeReader) u16() int    { return int(binary.LittleEndian.Uint16(r.take(2))) }
func (r *sbeReader) i64() int64  { return int64(binary.LittleEndian.Uint64(r.take(8))) }
func (r *sbeReader) skip(n int)  { r.take(n) }
func (r *sbeReader) more() bool  { return r.err == nil && r.off < len(r.b) }
func (r *sbeReader) seek(n int)  { r.off = n }
func (r *sbeReader) str() string { return string(r.take(int(r.u8()))) }

// optStr reads a trailing string that frames of an older schema version do not carry.
func (r *sbeReader) optStr() string {
	if r.more() {
		return r.str()
	}
	return ""
}

// num converts a fixed point int64 (exponent -8) to a number; the null sentinel becomes 0.
func num(v int64) utils.Num {
	if v == sbeNull {
		return 0
	}
	return utils.Num(float64(v) / 1e8)
}

func us2ms(v int64) int64 { return v / 1000 }

func enum(m map[uint8]string, v uint8) string { return m[v] }

// wsEnvelope is the JSON form of a channel push.
type wsEnvelope struct {
	Params struct {
		Channel string          `json:"channel"`
		Data    json.RawMessage `json:"data"`
	} `json:"params"`
}

func envelope(channel string, data interface{}) (*banexg.WsMsg, *errs.Error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, errs.New(errs.CodeMarshalFail, err)
	}
	var env wsEnvelope
	env.Params.Channel, env.Params.Data = channel, raw
	text, err := json.Marshal(&env)
	if err != nil {
		return nil, errs.New(errs.CodeMarshalFail, err)
	}
	return &banexg.WsMsg{Text: string(text)}, nil
}

// isSbe tells a binary frame from JSON text: the header carries schema id 1, JSON text never does.
func isSbe(raw []byte) bool {
	return len(raw) >= sbeHeaderLen && binary.LittleEndian.Uint16(raw[4:6]) == sbeSchemaID &&
		int(binary.LittleEndian.Uint16(raw[0:2]))+sbeHeaderLen <= len(raw)
}

// decodeWsFrame is Exchange.WsDecode.
func decodeWsFrame(client *banexg.WsClient, raw []byte) (*banexg.WsMsg, *errs.Error) {
	if !isSbe(raw) {
		return &banexg.WsMsg{Text: string(raw)}, nil
	}
	block := int(binary.LittleEndian.Uint16(raw[0:2]))
	tpl := int(binary.LittleEndian.Uint16(raw[2:4]))
	r := &sbeReader{b: raw[sbeHeaderLen:]}
	var channel string
	var data interface{}
	switch tpl {
	case tplTrade:
		channel, data = decodeTrade(r, block)
	case tplBook:
		channel, data = decodeBook(r, block)
	case tplOrder:
		channel, data = decodeOrder(r, block)
	case tplFill:
		channel, data = decodeFill(r, block)
	case tplPosition:
		channel, data = decodePosition(r, block)
	default:
		return nil, nil // heartbeat and channels this adapter does not subscribe
	}
	if r.err != nil {
		return nil, errs.NewMsg(errs.CodeWsInvalidMsg, "sbe template %d: %v", tpl, r.err)
	}
	return envelope(channel, data)
}

func decodeTrade(r *sbeReader, block int) (string, interface{}) {
	r.skip(8) // ts
	r.skip(8) // seq
	legacyID := r.i64()
	side := r.u8()
	price, size := r.i64(), r.i64()
	created := r.i64()
	typ := r.u8()
	r.seek(block)
	market := r.str()
	id := r.optStr() // the int64 id holds the low 64 bits of the real id only
	if id == "" {
		id = strconv.FormatInt(legacyID, 10)
	}
	return ChanTrades + "." + market, &Trade{ID: id, Market: market, Side: enum(sbeSides, side), Size: num(size),
		Price: num(price), CreatedAt: us2ms(created), TradeType: enum(sbeFillType, typ)}
}

// bookPush is a full snapshot of the order_book channel.
type bookPush struct {
	Market string         `json:"market"`
	SeqNo  int64          `json:"seq_no"`
	TsMs   int64          `json:"last_updated_at"`
	Bids   [][2]utils.Num `json:"bids"`
	Asks   [][2]utils.Num `json:"asks"`
}

func (r *sbeReader) group() [][2]utils.Num {
	size, n := r.u16(), r.u16()
	rows := make([][2]utils.Num, 0, n)
	for i := 0; i < n && r.err == nil; i++ {
		start := r.off
		p, s := r.i64(), r.i64()
		rows = append(rows, [2]utils.Num{num(p), num(s)})
		r.seek(start + size)
	}
	return rows
}

func decodeBook(r *sbeReader, block int) (string, interface{}) {
	ts, seq := r.i64(), r.i64()
	r.seek(block)
	bids, asks := r.group(), r.group()
	market := r.str()
	return ChanBook + "." + market, &bookPush{Market: market, SeqNo: seq, TsMs: us2ms(ts), Bids: bids, Asks: asks}
}

func decodeOrder(r *sbeReader, block int) (string, interface{}) {
	r.skip(8) // ts
	r.skip(8) // seq
	status, side, typ, tif := r.u8(), r.u8(), r.u8(), r.u8()
	price, trigger, size, open, avg := r.i64(), r.i64(), r.i64(), r.i64(), r.i64()
	created, updated := r.i64(), r.i64()
	r.skip(32 + 8 + 8) // account, receivedAt, publishedAt
	r.skip(1)          // stp
	flags := r.u8()
	r.seek(block)
	o := &Order{Status: enum(sbeStatus, status), Side: enum(sbeSides, side), Type: enum(sbeTypes, typ),
		Instruction: enum(sbeInstr, tif), Price: num(price), TriggerPrice: num(trigger), Size: num(size),
		RemainingSize: num(open), AvgFillPrice: num(avg), CreatedAt: us2ms(created), LastUpdatedAt: us2ms(updated)}
	if flags&1 != 0 {
		o.Flags = []string{"REDUCE_ONLY"}
	}
	o.ID, o.ClientID, o.Market, o.CancelReason = r.str(), r.str(), r.str(), r.str()
	return ChanOrders + "." + o.Market, o
}

func decodeFill(r *sbeReader, block int) (string, interface{}) {
	r.skip(8) // ts
	r.skip(8) // seq
	fillType, side, liq := r.u8(), r.u8(), r.u8()
	_ = fillType
	price, size, fee := r.i64(), r.i64(), r.i64()
	r.skip(8) // realizedPnl
	created := r.i64()
	r.seek(block)
	f := &Fill{Side: enum(sbeSides, side), Liquidity: enum(sbeLiq, liq), Price: num(price), Size: num(size),
		Fee: num(fee), CreatedAt: us2ms(created)}
	f.ID, f.OrderID, f.ClientID = r.str(), r.str(), r.str()
	r.str() // tradeId
	f.Market = r.str()
	f.FeeCurrency = r.optStr()
	return ChanFills + "." + f.Market, f
}

func decodePosition(r *sbeReader, block int) (string, interface{}) {
	r.skip(8) // ts
	r.skip(8) // seq
	side := r.u8()
	size, avg, upnl := r.i64(), r.i64(), r.i64()
	r.skip(8) // realizedPnl
	r.skip(8) // markPrice
	liq, lev, updated := r.i64(), r.i64(), r.i64()
	r.skip(32) // account
	r.skip(8)  // avgEntryPriceUsd
	cost := r.i64()
	r.seek(block - 1)
	status := r.u8()
	r.seek(block)
	p := &Position{Side: map[uint8]string{1: "LONG", 2: "SHORT"}[side], Status: enum(sbePosState, status),
		Size: num(size), AvgEntryPrice: num(avg), UnrealizedPnl: num(upnl), Leverage: num(lev),
		LiquidationPrice: num(liq), Cost: num(cost), LastUpdatedAt: us2ms(updated)}
	if side == 2 && p.Size > 0 { // the server sends the size as an absolute value
		p.Size = -p.Size
	}
	p.Market = r.str()
	p.ID = p.Market
	return ChanPositions, p
}

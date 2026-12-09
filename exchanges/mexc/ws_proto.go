package mexc

import (
	"errors"
	"strconv"

	"google.golang.org/protobuf/encoding/protowire"
)

// Hand written decoders for the spot WebSocket frames (https://github.com/mexcdevelop/websocket-proto).
// Every binary frame is a PushDataV3ApiWrapper; the oneof field number tells the body type.
const (
	pbBodyLimitDepth  = 303 // PublicLimitDepthsV3Api: snapshot of the top 5/10/20 levels
	pbBodyMyDeal      = 306 // PrivateDealsV3Api
	pbBodyAccount     = 307 // PrivateAccountV3Api
	pbBodyKline       = 308 // PublicSpotKlineV3Api
	pbBodyAggreDepth  = 313 // PublicAggreDepthsV3Api: incremental depth with from/to versions
	pbBodyAggreDeals  = 314 // PublicAggreDealsV3Api
	pbWrapperChannel  = 1
	pbWrapperSymbol   = 3
	pbWrapperCreate   = 5
	pbWrapperSend     = 6
	pbTradeTypeBuy    = 1 // tradeType: 1 buy, 2 sell
	pbSpotLevelPrice  = 1
	pbSpotLevelQty    = 2
	pbDepthAsks       = 1
	pbDepthBids       = 2
	pbAggreDepthFrom  = 4
	pbAggreDepthTo    = 5
	pbLimitDepthVer   = 4
	pbAggreDealsDeals = 1
	pbKlineInterval   = 1
	pbKlineStart      = 2
	pbKlineOpen       = 3
	pbKlineClose      = 4
	pbKlineHigh       = 5
	pbKlineLow        = 6
	pbKlineVolume     = 7
	pbKlineAmount     = 8
	pbKlineEnd        = 9
	pbDealPrice       = 1
	pbDealQty         = 2
	pbDealType        = 3
	pbDealTime        = 4
	pbDealID          = 5
	pbMyDealPrice     = 1
	pbMyDealQty       = 2
	pbMyDealAmount    = 3
	pbMyDealType      = 4
	pbMyDealMaker     = 5
	pbMyDealTradeID   = 7
	pbMyDealClientID  = 8
	pbMyDealOrderID   = 9
	pbMyDealFee       = 10
	pbMyDealFeeCoin   = 11
	pbMyDealTime      = 12
	pbAccountCoin     = 1
	pbAccountBalance  = 3
	pbAccountFrozen   = 5
	pbAccountTime     = 8
)

// pbVal is the raw value of a field: a varint or a length-delimited payload.
type pbVal struct {
	u uint64
	b []byte
}

func (v pbVal) s() string { return string(v.b) }
func (v pbVal) i() int64  { return int64(v.u) }

// pbEach calls fn for every field of the message b (fixed width fields are skipped).
func pbEach(b []byte, fn func(num protowire.Number, v pbVal)) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		var v pbVal
		switch typ {
		case protowire.VarintType:
			x, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			v.u, n = x, m
		case protowire.BytesType:
			x, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return protowire.ParseError(m)
			}
			v.b, n = x, m
		default:
			if n = protowire.ConsumeFieldValue(num, typ, b); n < 0 {
				return protowire.ParseError(n)
			}
			b = b[n:]
			continue
		}
		b = b[n:]
		fn(num, v)
	}
	return nil
}

type pbLevel struct{ Price, Qty string }

type pbDeal struct {
	Price, Qty string
	TradeType  int64
	Time       int64
	ID         string
}

type pbKline struct {
	Interval                            string
	Start, End                          int64
	Open, Close, High, Low, Volume, Amt string
}

type pbMyDeal struct {
	Price, Qty, Amount       string
	TradeType                int64
	Maker                    bool
	TradeID, ClientID, Order string
	FeeAmount, FeeCoin       string
	Time                     int64
}

type pbAccount struct {
	Coin, Balance, Frozen string
	Time                  int64
}

// spotFrame is a decoded wrapper; only the fields of the body selected by Body are set.
type spotFrame struct {
	Channel, Symbol      string
	CreateTime, SendTime int64
	Body                 int
	Asks, Bids           []pbLevel // depth bodies
	FromVersion          string    // aggre depth: first version of the batch
	ToVersion            string    // aggre depth: last version; limit depth: its version
	Deals                []pbDeal
	Kline                *pbKline
	MyDeal               *pbMyDeal
	Account              *pbAccount
}

func decodeSpotFrame(raw []byte) (*spotFrame, error) {
	f := &spotFrame{}
	var body []byte
	err := pbEach(raw, func(num protowire.Number, v pbVal) {
		switch num {
		case pbWrapperChannel:
			f.Channel = v.s()
		case pbWrapperSymbol:
			f.Symbol = v.s()
		case pbWrapperCreate:
			f.CreateTime = v.i()
		case pbWrapperSend:
			f.SendTime = v.i()
		case pbBodyLimitDepth, pbBodyMyDeal, pbBodyAccount, pbBodyKline, pbBodyAggreDepth, pbBodyAggreDeals:
			f.Body, body = int(num), v.b
		}
	})
	if err != nil {
		return nil, err
	}
	if f.Channel == "" {
		return nil, errors.New("mexc ws: protobuf frame without channel")
	}
	if f.Body == 0 {
		return f, nil // body type not handled by this adapter
	}
	switch f.Body {
	case pbBodyLimitDepth, pbBodyAggreDepth:
		err = f.decodeDepth(body)
	case pbBodyAggreDeals:
		err = f.decodeDeals(body)
	case pbBodyKline:
		err = f.decodeKline(body)
	case pbBodyMyDeal:
		err = f.decodeMyDeal(body)
	case pbBodyAccount:
		err = f.decodeAccount(body)
	}
	return f, err
}

func pbLevelOf(b []byte) (pbLevel, error) {
	var l pbLevel
	err := pbEach(b, func(num protowire.Number, v pbVal) {
		switch num {
		case pbSpotLevelPrice:
			l.Price = v.s()
		case pbSpotLevelQty:
			l.Qty = v.s()
		}
	})
	return l, err
}

func (f *spotFrame) decodeDepth(b []byte) error {
	var inner error
	err := pbEach(b, func(num protowire.Number, v pbVal) {
		switch {
		case num == pbDepthAsks || num == pbDepthBids:
			l, e := pbLevelOf(v.b)
			if e != nil {
				inner = e
			} else if num == pbDepthAsks {
				f.Asks = append(f.Asks, l)
			} else {
				f.Bids = append(f.Bids, l)
			}
		case f.Body == pbBodyAggreDepth && num == pbAggreDepthFrom:
			f.FromVersion = v.s()
		case f.Body == pbBodyAggreDepth && num == pbAggreDepthTo:
			f.ToVersion = v.s()
		case f.Body == pbBodyLimitDepth && num == pbLimitDepthVer:
			f.ToVersion = v.s()
		}
	})
	if err == nil {
		err = inner
	}
	return err
}

func (f *spotFrame) decodeDeals(b []byte) error {
	var inner error
	err := pbEach(b, func(num protowire.Number, v pbVal) {
		if num != pbAggreDealsDeals {
			return
		}
		var d pbDeal
		if e := pbEach(v.b, func(n protowire.Number, x pbVal) {
			switch n {
			case pbDealPrice:
				d.Price = x.s()
			case pbDealQty:
				d.Qty = x.s()
			case pbDealType:
				d.TradeType = x.i()
			case pbDealTime:
				d.Time = x.i()
			case pbDealID:
				d.ID = x.s()
			}
		}); e != nil {
			inner = e
		}
		f.Deals = append(f.Deals, d)
	})
	if err == nil {
		err = inner
	}
	return err
}

func (f *spotFrame) decodeKline(b []byte) error {
	k := &pbKline{}
	f.Kline = k
	return pbEach(b, func(num protowire.Number, v pbVal) {
		switch num {
		case pbKlineInterval:
			k.Interval = v.s()
		case pbKlineStart:
			k.Start = v.i()
		case pbKlineOpen:
			k.Open = v.s()
		case pbKlineClose:
			k.Close = v.s()
		case pbKlineHigh:
			k.High = v.s()
		case pbKlineLow:
			k.Low = v.s()
		case pbKlineVolume:
			k.Volume = v.s()
		case pbKlineAmount:
			k.Amt = v.s()
		case pbKlineEnd:
			k.End = v.i()
		}
	})
}

func (f *spotFrame) decodeMyDeal(b []byte) error {
	d := &pbMyDeal{}
	f.MyDeal = d
	return pbEach(b, func(num protowire.Number, v pbVal) {
		switch num {
		case pbMyDealPrice:
			d.Price = v.s()
		case pbMyDealQty:
			d.Qty = v.s()
		case pbMyDealAmount:
			d.Amount = v.s()
		case pbMyDealType:
			d.TradeType = v.i()
		case pbMyDealMaker:
			d.Maker = v.u != 0
		case pbMyDealTradeID:
			d.TradeID = v.s()
		case pbMyDealClientID:
			d.ClientID = v.s()
		case pbMyDealOrderID:
			d.Order = v.s()
		case pbMyDealFee:
			d.FeeAmount = v.s()
		case pbMyDealFeeCoin:
			d.FeeCoin = v.s()
		case pbMyDealTime:
			d.Time = v.i()
		}
	})
}

func (f *spotFrame) decodeAccount(b []byte) error {
	a := &pbAccount{}
	f.Account = a
	return pbEach(b, func(num protowire.Number, v pbVal) {
		switch num {
		case pbAccountCoin:
			a.Coin = v.s()
		case pbAccountBalance:
			a.Balance = v.s()
		case pbAccountFrozen:
			a.Frozen = v.s()
		case pbAccountTime:
			a.Time = v.i()
		}
	})
}

func (l pbLevel) values() [2]float64 {
	p, _ := strconv.ParseFloat(l.Price, 64)
	q, _ := strconv.ParseFloat(l.Qty, 64)
	return [2]float64{p, q}
}

func pbLevels(ls []pbLevel) [][2]float64 {
	res := make([][2]float64, len(ls))
	for i, l := range ls {
		res[i] = l.values()
	}
	return res
}

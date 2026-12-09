package backpack

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	evOrderFill      = "orderFill"
	evOrderCancelled = "orderCancelled"
	evOrderExpired   = "orderExpired"
	evTriggerFailed  = "triggerFailed"
)

// myTradeOf converts an account.orderUpdate event: orderFill yields the fill, the terminal events without a
// fill (cancelled, expired, trigger failed) yield the order state; other events yield nil.
func (e *Backpack) myTradeOf(f utils.Fields) *banexg.MyTrade {
	status, ok := orderStatus[f.Str("X")]
	if !ok {
		status = banexg.OdStatusOpen
	}
	filled := f.Num("z")
	mt := &banexg.MyTrade{
		Trade: banexg.Trade{Symbol: e.symbolOf(f.Str("s")), Side: fromSide(f.Str("S")), Type: strings.ToLower(f.Str("o")),
			Order: f.Str("i"), Timestamp: int64(f.Num("T")) / 1000},
		Filled: filled, ClientID: f.Str("c"), State: status, ReduceOnly: f.Bool("r"), PosSide: posSideOf(f.Str("s")),
	}
	if filled > 0 {
		mt.Average = f.Num("Z") / filled
	}
	switch f.Str("e") {
	case evOrderFill:
		mt.ID, mt.Amount, mt.Price, mt.Maker = f.Str("t"), f.Num("l"), f.Num("L"), f.Bool("m")
		if fee := f.Num("n"); fee != 0 {
			mt.Fee = &banexg.Fee{IsMaker: mt.Maker, Currency: e.SafeCurrencyCode(f.Str("N")), Cost: fee}
		}
	case evOrderCancelled, evOrderExpired, evTriggerFailed:
		mt.ID, mt.Amount, mt.Price = mt.Order+":"+utils.FmtFloat(filled), f.Num("q"), f.Num("p")
	default:
		return nil
	}
	mt.Cost = mt.Amount * mt.Price
	return mt
}

func (e *Backpack) handleWsOrder(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	f, err := utils.DecodeFields(raw)
	if err != nil {
		return err
	}
	stamp(client, banexg.WsKey(WsOrder, f.Str("s")))
	if mt := e.myTradeOf(f); mt != nil {
		banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), mt, true)
	}
	return nil
}

type wsBalance struct {
	Asset     string    `json:"a"`
	Available utils.Num `json:"A"`
	Locked    utils.Num `json:"L"`
	Staked    utils.Num `json:"S"`
	Time      int64     `json:"T"` // microseconds
}

// handleWsBalance merges the pushed asset (absolute quantities) into the cached balances and publishes a copy.
func (e *Backpack) handleWsBalance(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var b wsBalance
	if err := utils.UnmarshalTo(raw, &b); err != nil {
		return err
	}
	acc, err := e.GetAccount(client.AccName)
	if err != nil {
		return err
	}
	code := e.SafeCurrencyCode(b.Asset)
	acc.LockBalance.Lock()
	cur := acc.MarBalances[banexg.MarketSpot]
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	if cur != nil {
		for k, v := range cur.Assets {
			cp := *v
			res.Assets[k] = &cp
		}
	}
	res.Assets[code] = &banexg.Asset{Code: code, Free: float64(b.Available), Used: float64(b.Locked + b.Staked),
		Total: float64(b.Available + b.Locked + b.Staked)}
	res.TimeStamp = b.Time / 1000
	res.Init()
	acc.MarBalances[banexg.MarketSpot], acc.MarBalances[banexg.MarketLinear] = res, res
	acc.LockBalance.Unlock()
	stamp(client, banexg.WsKey(WsBalance))
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), res, true)
	return nil
}

func (e *Backpack) handleWsPosition(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	f, err := utils.DecodeFields(raw)
	if err != nil {
		return err
	}
	pos := parseWsPosition(e, f)
	e.mergePosition(client.AccName, pos)
	stamp(client, banexg.WsKey(WsPosition))
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), []*banexg.Position{pos}, true)
	return nil
}

// parseWsPosition reads an account.positionUpdate event (the snapshot sent on subscribe has no "e").
func parseWsPosition(e *Backpack, f utils.Fields) *banexg.Position {
	pos := newPosition(e, f.Str("s"), f.Num("q"), f.Num("B"), f.Num("M"), f.Num("P"), f.Num("f"), f.Num("m"))
	pos.ID = f.Str("i")
	if t := int64(f.Num("T")); t > 0 {
		pos.TimeStamp = t / 1000
	}
	return pos
}

// mergePosition applies a pushed position to the account cache; a closed position (quantity 0) is removed.
func (e *Backpack) mergePosition(accName string, pos *banexg.Position) {
	if acc, err := e.GetAccount(accName); err == nil {
		acc.MergePositions(banexg.MarketLinear, nil, []*banexg.Position{pos})
	}
}

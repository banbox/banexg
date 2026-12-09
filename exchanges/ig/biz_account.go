package ig

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// igTimeLayouts are the date formats of IG responses (all UTC when the field is *UTC / ISO).
var igTimeLayouts = []string{"2006/01/02 15:04:05.000", "2006/01/02 15:04:05", "2006-01-02T15:04:05.000",
	"2006-01-02T15:04:05", "2006-01-02T15:04", time.RFC3339}

// msSuffix matches the "yyyy/MM/dd HH:mm:ss:SSS" form of position dates, whose milliseconds follow a colon
// (Go layouts only know a dot or comma there).
var msSuffix = regexp.MustCompile(`(\d{2}:\d{2}:\d{2}):(\d{3})$`)

// parseTime parses an IG date into unix milliseconds (0 when empty or unknown).
func parseTime(s string) int64 {
	s = msSuffix.ReplaceAllString(s, "$1.$2")
	for _, layout := range igTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

// FetchBalance maps the account of the session: Total is funds plus open P&L (equity), Used the margin
// (deposit), Free the amount available to deal, all in the account currency.
func (e *IG) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	s, err := e.ensureSession(acc.Name)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Accounts []json.RawMessage `json:"accounts"`
	}
	if err = e.get(MethodAccounts, accArgs(params), &rsp); err != nil {
		return nil, err
	}
	items, infos, err := utils.DecodeRows[AccountRaw](rsp.Accounts)
	if err != nil {
		return nil, err
	}
	for i, a := range items {
		if a.AccountID != s.accountID {
			continue
		}
		ccy := e.SafeCurrencyCode(a.Currency)
		b := a.Balance
		asset := &banexg.Asset{Code: ccy, Free: float64(b.Available), Used: float64(b.Deposit),
			Total: float64(b.Balance + b.ProfitLoss), UPol: float64(b.ProfitLoss)}
		asset.Equity, asset.Margin, asset.MarginFree = asset.Total, asset.Used, asset.Free
		return &banexg.Balances{
			TimeStamp: e.MilliSeconds(),
			Free:      map[string]float64{ccy: asset.Free},
			Used:      map[string]float64{ccy: asset.Used},
			Total:     map[string]float64{ccy: asset.Total},
			Assets:    map[string]*banexg.Asset{ccy: asset},
			Info:      infos[i],
		}, nil
	}
	return nil, errs.NewMsg(errs.CodeAccKeyError, "ig account %s not found in the client accounts", s.accountID)
}

func (e *IG) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

// FetchPositions returns one Position per open deal (IG positions are deals with a dealId, so opposite deals of
// one epic coexist: Hedged is true). Position.ID is the dealId. IG reports no per-deal P&L; UnrealizedPnl is 0.
func (e *IG) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var rsp struct {
		Positions []json.RawMessage `json:"positions"`
	}
	if err := e.get(MethodPositions, accArgs(params), &rsp); err != nil {
		return nil, err
	}
	items, infos, err := utils.DecodeRows[PositionRaw](rsp.Positions)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, p := range items {
		symbol := e.SymbolByID(p.Market.Epic, "")
		if _, ok := set[symbol]; set != nil && !ok {
			continue
		}
		side, mark := banexg.PosSideLong, float64(p.Market.Bid)
		if strings.EqualFold(p.Position.Direction, "SELL") {
			side, mark = banexg.PosSideShort, float64(p.Market.Offer)
		}
		if f := float64(p.Market.ScalingFactor); f > 1 {
			mark = unscale(mark, f, math.Log10(f)+1) // the dealing decimals beyond the scale are unknown here
		}
		lvg := 0
		if m, ok := e.GetMarketBy(symbol); ok {
			lvg = int(m.Limits.Leverage.Max)
		}
		res = append(res, &banexg.Position{
			ID:              p.Position.DealID,
			Symbol:          symbol,
			TimeStamp:       parseTime(p.Position.CreatedDateUTC),
			OpenTime:        parseTime(p.Position.CreatedDateUTC),
			StopLossPrice:   float64(p.Position.StopLevel),
			TakeProfitPrice: float64(p.Position.LimitLevel),
			Hedged:          true,
			Side:            side,
			Contracts:       float64(p.Position.Size),
			ContractSize:    max(float64(p.Position.ContractSize), 1),
			EntryPrice:      float64(p.Position.Level),
			MarkPrice:       mark,
			Leverage:        lvg,
			MarginMode:      banexg.MarginCross,
			Info:            infos[i],
		})
	}
	return res, nil
}

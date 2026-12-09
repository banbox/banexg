package kraken

import (
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance returns Spot balances (BalanceEx), or the flexible futures wallet for linear markets.
// Spot staking/reward sub-balances (BTC.M, ETH2.S ...) are summed into their base asset.
func (e *Kraken) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		raw, err := e.RequestData("FetchBalance", MethodSpotBalanceEx, args)
		if err != nil {
			return nil, err
		}
		items, _, err := decodeMap[SpotBalance](raw)
		if err != nil {
			return nil, err
		}
		res := parseSpotBalances(items)
		res.Info = banexg.NewInfo(raw)
		return res, nil
	}
	if marketType != banexg.MarketLinear {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "kraken supports spot/linear, got: %s", marketType)
	}
	raw, err := e.RequestData("FetchBalance", MethodFutAccounts, args)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Accounts struct {
			Flex struct {
				Currencies map[string]FutCurrency `json:"currencies"`
			} `json:"flex"`
		} `json:"accounts"`
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	res := parseFutBalances(rsp.Accounts.Flex.Currencies)
	_ = utils.UnmarshalTo(raw, &res.Info)
	return res, nil
}

func parseSpotBalances(items map[string]*SpotBalance) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for id, it := range items {
		code := codeOf(id)
		ast := res.Assets[code]
		if ast == nil {
			ast = &banexg.Asset{Code: code}
			res.Assets[code] = ast
		}
		ast.Total += float64(it.Balance)
		ast.Used += float64(it.HoldTrade)
		ast.Free += float64(it.Balance - it.HoldTrade)
	}
	return res.Init()
}

// parseFutBalances reads accounts.flex.currencies: quantity is the wallet amount, available what can still be used.
func parseFutBalances(items map[string]FutCurrency) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for id, it := range items {
		res.Assets[codeOf(id)] = futAsset(codeOf(id), it)
	}
	return res.Init()
}

func futAsset(code string, it FutCurrency) *banexg.Asset {
	return &banexg.Asset{Code: code, Free: float64(it.Available), Used: float64(it.Quantity - it.Available), Total: float64(it.Quantity)}
}

func (e *Kraken) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchPositions", symbols, params)
}

func (e *Kraken) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchAccountPositions", symbols, params)
}

func (e *Kraken) fetchPositions(caller string, symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamSettleCoins)
	if _, _, err := e.LoadArgsMarketType(args, symbols...); err != nil {
		return nil, err
	}
	rsp, err := requestTo[struct {
		OpenPositions []FutPosition `json:"openPositions"`
	}](e, caller, MethodFutPositions, args)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for _, p := range rsp.OpenPositions {
		m := e.marketByID(p.Symbol, banexg.MarketLinear)
		if m == nil {
			continue
		}
		if _, ok := set[m.Symbol]; len(set) > 0 && !ok {
			continue
		}
		pos := parsePosition(m, &p)
		e.cacheLeverage(e.GetAccName(args), pos.Symbol, pos.Leverage)
		res = append(res, pos)
	}
	return res, nil
}

// parsePosition converts an open position. Flexible futures positions are cross margined unless the account set an
// isolated max leverage; the REST endpoint reports neither mark price nor margin (the WebSocket feed does).
func parsePosition(m *banexg.Market, p *FutPosition) *banexg.Position {
	side := banexg.PosSideLong
	if strings.ToLower(p.Side) == banexg.PosSideShort {
		side = banexg.PosSideShort
	}
	size := math.Abs(float64(p.Size))
	pos := &banexg.Position{
		Symbol:           m.Symbol,
		TimeStamp:        utils.ParseTimeMs(p.FillTime),
		Side:             side,
		Contracts:        size,
		ContractSize:     m.ContractSize,
		EntryPrice:       float64(p.Price),
		MarkPrice:        float64(p.MarkPrice),
		Notional:         size * m.ContractSize * float64(p.Price),
		Leverage:         int(math.Round(float64(max(p.MaxFixedLeverage, p.CrossMaxLeverage)))),
		InitialMargin:    float64(p.InitialMargin),
		MaintMargin:      float64(p.MaintMargin),
		UnrealizedPnl:    float64(p.UnrealizedPnl),
		LiquidationPrice: float64(p.LiquidationPrice),
		MarginMode:       banexg.MarginCross,
	}
	if p.MaxFixedLeverage > 0 {
		pos.Isolated, pos.MarginMode = true, banexg.MarginIsolated
	}
	return pos
}

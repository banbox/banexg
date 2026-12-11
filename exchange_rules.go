package banexg

import "strings"

// Published rules of listing exchanges, shared by every adapter so that brokers and data vendors of one exchange
// agree. Only rules that are properties of the exchange (not of a broker or an account) and that were checked against
// the exchange rulebooks are here; everything else stays unknown. The tables hold the rules in force now; dated
// changes are noted where they are known, history is not modelled.
//
// Sources (checked 2026-12):
//   - SSE Trading Rules (2026 revision, 上证发〔2026〕41号, effective 2026-07-06): 3.1.4 T+1; 3.3.8 buys in multiples
//     of 100 shares, a sell remainder below 100 in one order; 3.3.13 ±10% (risk-warning stocks of the main board had
//     ±5% until 2026-07-03 and ±10% from 2026-07-06); 6.6 STAR ±20%; 6.7 STAR orders of at least 200 shares (1-share
//     increments above per SSE investor material), a sell remainder below 200 in one order.
//   - SZSE Trading Rules: the same lot and T+1 rules; ChiNext ±20% since 2020-08-24.
//   - BSE Trading Rules (北证公告〔2026〕17号): 3.1.4 T+1; 3.3.8 orders of at least 100 shares (no multiple is
//     required), a sell remainder below 100 in one order; 3.3.11 ±30%.
//   - Stamp duty on A-share sales and the CSDC transfer fee are charged on stocks of all three exchanges; ETFs pay
//     neither in secondary trading. A-share cash accounts cannot sell short (margin accounts only).
//   - SHFE and INE distinguish close-today from close-yesterday orders; DCE, CZCE, CFFEX and GFEX take one close
//     flag (which position it consumes is broker-side accounting and depends on the product's close-today fee, so
//     it is CloseModeFlag, not an order). Cash settled: CFFEX stock index futures (IF IH IC IM) and INE EC;
//     physical: CFFEX treasury futures, SHFE, CZCE, GFEX and the other INE products. DCE lists cash-settled
//     monthly-average contracts under the product letters of physical ones, so its delivery is left unknown.
//   - HKEX securities: no daily price limit, T+2 settlement, shares bought can be sold the same day, stamp duty on
//     stocks (ETFs exempt since 2015-02-13). US equities: no daily price limit, T+1 settlement since 2024-05-28,
//     any whole number of shares can be ordered.

// Listing boards with rules of their own (StockSpec.Board).
const (
	BoardMain    = "main"
	BoardSTAR    = "star"    // SSE STAR Market 科创板
	BoardChiNext = "chinext" // SZSE ChiNext 创业板
	BoardBSE     = "bse"     // Beijing Stock Exchange
)

// CNBoardOf returns the board of a China A-share from its exchange (MIC) and 6-digit code, "" when mic is not one of
// the three mainland stock exchanges. It applies to stocks only (funds and bonds have no board).
func CNBoardOf(mic, code string) string {
	switch mic {
	case "XSHG":
		if strings.HasPrefix(code, "688") || strings.HasPrefix(code, "689") {
			return BoardSTAR
		}
		return BoardMain
	case "XSHE":
		if strings.HasPrefix(code, "30") {
			return BoardChiNext
		}
		return BoardMain
	case "BJSE":
		return BoardBSE
	}
	return ""
}

var cnFutureMICs = map[string]string{ // MIC -> close mode
	"XSGE": CloseModeTodayFlag, "XINE": CloseModeTodayFlag,
	"XDCE": CloseModeFlag, "XZCE": CloseModeFlag, "CCFX": CloseModeFlag, "GFEX": CloseModeFlag,
}

var usEquityMICs = map[string]bool{"XNAS": true, "XNYS": true, "ARCX": true, "XASE": true, "BATS": true}

// ExchangeRules returns the published trading rules of an instrument class on a listing exchange, nil when none is
// recorded. mic is an ISO 10383 MIC or a known exchange code; asset is Market.Asset; board is StockSpec.Board
// (CNBoardOf); product is Market.Product of futures. The result is a fresh copy the caller may change. Fields the
// rules do not fix for the whole class stay unknown (the T+N of China ETFs depends on the fund category).
func ExchangeRules(mic, asset, board, product string) *TradeRules {
	mic = ExchangeMIC(mic)
	switch mic {
	case "XSHG", "XSHE", "BJSE":
		switch asset {
		case AssetStock:
			r := &TradeRules{SellLockDays: Days(1), ShortSell: TriNo, PriceLimit: TriYes, OddLot: OddLotCloseAll,
				MinBuyQty: 100, BuyQtyStep: 100, SettleDays: Days(1), StampDuty: TriYes, TransferFee: TriYes}
			if board == "" {
				board = BoardMain
				if mic == "BJSE" {
					board = BoardBSE
				}
			}
			switch board {
			case BoardMain:
				r.LimitUpPct, r.LimitDownPct = 0.1, 0.1
			case BoardChiNext:
				r.LimitUpPct, r.LimitDownPct = 0.2, 0.2
			case BoardSTAR:
				r.LimitUpPct, r.LimitDownPct, r.MinBuyQty, r.BuyQtyStep = 0.2, 0.2, 200, 1
			case BoardBSE:
				r.LimitUpPct, r.LimitDownPct, r.BuyQtyStep = 0.3, 0.3, 1
			}
			return r
		case AssetETF: // T+N and the band (10% or 20%) depend on the fund
			return &TradeRules{ShortSell: TriNo, PriceLimit: TriYes, OddLot: OddLotCloseAll, MinBuyQty: 100, BuyQtyStep: 100,
				StampDuty: TriNo, TransferFee: TriNo}
		}
	case "XHKG":
		switch asset {
		case AssetStock:
			return &TradeRules{SellLockDays: Days(0), PriceLimit: TriNo, SettleDays: Days(2), StampDuty: TriYes}
		case AssetETF:
			return &TradeRules{SellLockDays: Days(0), PriceLimit: TriNo, SettleDays: Days(2), StampDuty: TriNo}
		}
	}
	if usEquityMICs[mic] && (asset == AssetStock || asset == AssetETF) {
		return &TradeRules{SellLockDays: Days(0), PriceLimit: TriNo, OddLot: OddLotAny, SettleDays: Days(1)}
	}
	if mode, ok := cnFutureMICs[mic]; ok && asset == AssetFuture {
		r := &TradeRules{SellLockDays: Days(0), ShortSell: TriYes, PriceLimit: TriYes, CloseMode: mode, SettleDays: Days(0)}
		p := strings.ToUpper(product)
		switch {
		case p == "":
		case mic == "CCFX" && (p == "IF" || p == "IH" || p == "IC" || p == "IM"), mic == "XINE" && p == "EC":
			r.Delivery = DeliveryCash
		case mic == "CCFX" && (p == "TS" || p == "TF" || p == "T" || p == "TL"), mic == "XINE", mic == "XSGE", mic == "XZCE", mic == "GFEX":
			r.Delivery = DeliveryPhysical
		}
		return r
	}
	return nil
}

// ApplyExchangeRules fills the unknown fields of m.Rules with the published rules of its listing exchange
// (ExchangeRules by ListingMIC, Asset, StockSpec.Board and Product); what the adapter already set is kept. Markets of
// exchanges without recorded rules are left as they are. Options have no recorded rules.
func ApplyExchangeRules(m *Market) {
	if m == nil || m.Option {
		return
	}
	board := ""
	if m.Stock != nil {
		board = m.Stock.Board
	}
	if def := ExchangeRules(m.ExgReal, m.Asset, board, m.Product); def != nil {
		m.Rules = m.Rules.Merge(def)
	}
}

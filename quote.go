package banexg

import "github.com/banbox/banexg/errs"

// Ticker is a market snapshot. BaseVolume and QuoteVolume are in the units of Kline.Volume and Kline.Quote
// (inverse contracts included); BidVolume and AskVolume are in the units of order book sizes, see Trade.
type Ticker struct {
	Symbol        string  `json:"symbol"`
	TimeStamp     int64   `json:"timestamp"`
	Bid           float64 `json:"bid"`
	BidVolume     float64 `json:"bidVolume"`
	Ask           float64 `json:"ask"`
	AskVolume     float64 `json:"askVolume"`
	High          float64 `json:"high"`
	Low           float64 `json:"low"`
	Open          float64 `json:"open"`
	Close         float64 `json:"close"`
	Last          float64 `json:"last"`
	Change        float64 `json:"change"`     // Last - PreviousClose
	Percentage    float64 `json:"percentage"` // Change/PreviousClose*100，百分数（5 表示 5%）
	Average       float64 `json:"average"`
	Vwap          float64 `json:"vwap"`
	BaseVolume    float64 `json:"baseVolume"`
	QuoteVolume   float64 `json:"quoteVolume"`
	PreviousClose float64 `json:"previousClose"` // 涨跌基准：24h滚动行情为24小时前价格，有昨收的品种为昨收（期货用昨收，昨结见PrevSettle）
	MarkPrice     float64 `json:"markPrice"`
	IndexPrice    float64 `json:"indexPrice"`
	OpenInterest  float64 `json:"openInterest"` // 持仓量（合约）
	Settle        float64 `json:"settle"`       // 当日结算价（期货），未出则为0
	PrevSettle    float64 `json:"prevSettle"`   // 昨结算价（期货）
	UpperLimit    float64 `json:"upperLimit"`   // 涨停价/价格上限，无则为0
	LowerLimit    float64 `json:"lowerLimit"`   // 跌停价/价格下限，无则为0
	Status        string  `json:"status"`       // 此刻的交易状态，空=正常交易，取值同Market.Status（StatusSuspended等）
	Info          *Info   `json:"info"`
}

type OHLCVArr = [6]float64

// Kline is one bar. Units are the same on every venue, market and path (REST, stream, archive):
//   - Volume and BuyVolume are quantities of the base asset. Contract counts are converted by ContractSize; this
//     includes inverse contracts, whose Volume is the coin amount, unlike their order, trade and book amounts.
//     Lot-quoted products (Market.Asset set) keep the venue's lots.
//   - Quote is the turnover in the quote currency (options: premium turnover in the price currency); for inverse
//     contracts it is the face value, contracts x ContractSize. 0 means the venue serves none.
//
// Where an inverse venue serves only the face value, Volume is estimated, see EstBaseVolume.
type Kline struct {
	Time      int64
	Open      float64
	High      float64
	Low       float64
	Close     float64
	Volume    float64
	Quote     float64 // volume in quote
	BuyVolume float64 // taker buy volume
	TradeNum  int64
}

// AggKlines merges ascending bars into the buckets named by start (the open time of the bucket holding a time).
func AggKlines(bars []*Kline, start func(int64) int64) []*Kline {
	var res []*Kline
	for _, b := range bars {
		t := start(b.Time)
		if n := len(res); n > 0 && res[n-1].Time == t {
			c := res[n-1]
			c.High, c.Low, c.Close = max(c.High, b.High), min(c.Low, b.Low), b.Close
			c.Volume, c.Quote = c.Volume+b.Volume, c.Quote+b.Quote
			c.BuyVolume, c.TradeNum = c.BuyVolume+b.BuyVolume, c.TradeNum+b.TradeNum
			continue
		}
		c := *b
		c.Time = t
		res = append(res, &c)
	}
	return res
}

type PairTFKline struct {
	Kline
	Symbol    string
	TimeFrame string
}

// Trade is one public fill. Amount, like order book sizes, is in the base asset, except for inverse contracts
// (contracts) and lot-quoted products (lots). Cost is Amount x Price, or for inverse contracts the quote-currency
// face value Amount x ContractSize (FillCost), so the Cost of inverse fills adds up to Kline.Quote and
// Cost / Price to Kline.Volume.
type Trade struct {
	ID        string  `json:"id"`        // 交易ID
	Symbol    string  `json:"symbol"`    // 币种ID
	Side      string  `json:"side"`      // buy/sell
	Type      string  `json:"type"`      // market/limit
	Amount    float64 `json:"amount"`    // 当前交易的数量
	Price     float64 `json:"price"`     // 价格
	Cost      float64 `json:"cost"`      // Amount x Price，不含合约乘数
	Order     string  `json:"order"`     // 当前交易所属订单号
	Timestamp int64   `json:"timestamp"` // 时间戳
	Maker     bool    `json:"maker"`     // 是否maker
	Fee       *Fee    `json:"fee"`       // 手续费
	Info      *Info   `json:"info"`
}

type MyTrade struct {
	Trade
	Filled     float64 `json:"filled"`     // 订单累计成交量（不止当前交易）
	ClientID   string  `json:"clientID"`   // 客户端订单ID
	AlgoId     string  `json:"algoId"`     // 触发此订单的算法订单ID（OKX触发单触发后会生成新ordId）
	Average    float64 `json:"average"`    // 平均成交价格
	State      string  `json:"state"`      // 状态
	PosSide    string  `json:"posSide"`    // 持仓方向 PosSideLong/PosSideShort，单向（净持仓）模式为PosSideBoth
	ReduceOnly bool    `json:"reduceOnly"` // 是否是只减仓单
	Info       *Info   `json:"info"`
}

type LastPrice struct {
	Symbol    string  `json:"symbol"`
	Timestamp int64   `json:"timestamp"`
	Price     float64 `json:"price"`
	Info      *Info   `json:"info"`
}

func (k *Kline) Clone() *Kline {
	return &Kline{
		Time:      k.Time,
		Open:      k.Open,
		High:      k.High,
		Low:       k.Low,
		Close:     k.Close,
		Volume:    k.Volume,
		Quote:     k.Quote,
		BuyVolume: k.BuyVolume,
		TradeNum:  k.TradeNum,
	}
}

func (k *Kline) TimeMS() int64 {
	return k.Time
}

// BuildSymbolSet converts symbols to a lookup set. Returns nil for empty input.
func BuildSymbolSet(symbols []string) map[string]struct{} {
	if len(symbols) == 0 {
		return nil
	}
	result := make(map[string]struct{}, len(symbols))
	for _, sym := range symbols {
		result[sym] = struct{}{}
	}
	return result
}

// FilterTickers filters tickers by symbolSet when provided.
func FilterTickers(tickers []*Ticker, symbolSet map[string]struct{}) []*Ticker {
	if len(tickers) == 0 {
		return nil
	}
	result := make([]*Ticker, 0, len(tickers))
	for _, ticker := range tickers {
		if ticker == nil || ticker.Symbol == "" {
			continue
		}
		if symbolSet != nil {
			if _, ok := symbolSet[ticker.Symbol]; !ok {
				continue
			}
		}
		result = append(result, ticker)
	}
	return result
}

// TickersToLastPrices converts tickers to last price list; filters by symbolSet when provided.
func TickersToLastPrices(tickers []*Ticker, symbolSet map[string]struct{}) []*LastPrice {
	if len(tickers) == 0 {
		return nil
	}
	filtered := FilterTickers(tickers, symbolSet)
	result := make([]*LastPrice, 0, len(filtered))
	for _, ticker := range filtered {
		result = append(result, &LastPrice{
			Symbol:    ticker.Symbol,
			Timestamp: ticker.TimeStamp,
			Price:     ticker.Last,
			Info:      ticker.Info,
		})
	}
	return result
}

// TickersToPriceMap converts tickers to symbol->last price map; filters by symbolSet when provided.
func TickersToPriceMap(tickers []*Ticker, symbolSet map[string]struct{}) map[string]float64 {
	result := make(map[string]float64, len(tickers))
	for _, ticker := range FilterTickers(tickers, symbolSet) {
		result[ticker.Symbol] = ticker.Last
	}
	return result
}

// LastPrices returns the last prices of symbols (all when empty): the venue's LastPriceFetcher, else its tickers.
func LastPrices(v Venue, symbols []string, params map[string]interface{}) ([]*LastPrice, *errs.Error) {
	if f, ok := v.(LastPriceFetcher); ok {
		return f.FetchLastPrices(symbols, params)
	}
	f, err := As[TickerFetcher](v)
	if err != nil {
		return nil, err
	}
	tickers, err := f.FetchTickers(symbols, params)
	if err != nil {
		return nil, err
	}
	return TickersToLastPrices(tickers, nil), nil
}

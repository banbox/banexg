package banexg

import (
	"context"
	"io"

	"github.com/banbox/banexg/errs"
)

// OHLCVArchiveFetcher is an optional exchange capability for immutable
// historical candlestick files. Callers can fall back to FetchOHLCV when
// available is false; an error means the archive request itself failed.
type OHLCVArchiveFetcher interface {
	FetchOHLCVArchive(ctx context.Context, symbol, timeframe string, startMS, endMS int64) (
		klines []*Kline, available bool, err *errs.Error)
}

// PriceOHLCVArchiveFetcher is an optional exchange capability for immutable
// historical price-index candlestick files (priceType: "mark", "index", "premiumIndex").
// Callers can fall back to FetchOHLCV with params[banexg.ParamPriceType] when available is false.
type PriceOHLCVArchiveFetcher interface {
	FetchPriceOHLCVArchive(ctx context.Context, priceType, symbol, timeframe string, startMS, endMS int64) (
		klines []*Kline, available bool, err *errs.Error)
}

// FundingRateArchiveFetcher is an optional exchange capability for immutable
// historical funding rate files. Callers can fall back to FetchFundingRateHistory
// when available is false; an error means the archive request itself failed.
type FundingRateArchiveFetcher interface {
	FetchFundingRateArchive(ctx context.Context, symbol string, startMS, endMS int64) (
		rates []*FundingRate, available bool, err *errs.Error)
}

// DerivativesMetricsArchiveFetcher is an optional exchange capability for
// immutable historical open interest and long/short ratio archive files,
// resampled to timeframe using closing ("last") snapshot semantics.
type DerivativesMetricsArchiveFetcher interface {
	FetchDerivativesMetricsArchive(ctx context.Context, symbol, timeframe string, startMS, endMS int64) (
		items []*DerivativesMetric, available bool, err *errs.Error)
}

// DerivativesMetricsFetcher is an optional exchange capability for historical
// derivatives open interest and long/short ratio snapshots over [startMS, endMS]
// (combining historical archives and recent REST endpoints when supported).
type DerivativesMetricsFetcher interface {
	FetchDerivativesMetrics(ctx context.Context, symbol, timeframe string, startMS, endMS int64, limit int, params map[string]interface{}) (
		items []*DerivativesMetric, supported bool, err *errs.Error)
}

/*
Interface forest 接口森林

Every access point (exchange, broker, data vendor) is a Venue. What else it can do is
expressed by small capability interfaces; an adapter has a capability only if it really
implements it, so a type assertion is a truthful capability check:

	exg, _ := bex.New("binance", nil)            // Venue
	if f, ok := exg.(banexg.FundingFetcher); ok { ... }
	tr, err := banexg.As[banexg.TradingVenue](exg) // or assert a whole bundle at once

Capabilities (leaves):

	market data   OHLCVFetcher  TickerFetcher  OrderBookFetcher  ServerClockFetcher
	              OrderBookWatcher  OHLCVWatcher  TradeWatcher
	account       BalanceFetcher  AccountAccessFetcher  OrderFetcher  PositionFetcher  IncomeFetcher
	              MyTradeWatcher  BalanceWatcher  PositionWatcher  AccountConfigWatcher
	trading       OrderTrader  OrderEditor
	derivatives   LeverageSetter  LeverageBrackets  FundingFetcher  MarkPriceWatcher
	asset class   see venue_*.go (calendar, corporate actions, contract chains, swap rates, bonds ...)
	misc          see the other optional interfaces of this package (MyTradesFetcher, MarginModeSetter ...)

Bundles (compositions for common caller needs):

	DataSource    = Venue + OHLCVFetcher
	TradingVenue  = DataSource + TickerFetcher + OrderBookFetcher + BalanceFetcher + OrderFetcher + OrderTrader
	SpotExchange  = TradingVenue + market data watchers + MyTradeWatcher + BalanceWatcher

Per-market support inside a capability (e.g. funding only on swap markets) is reported
at runtime by Venue.HasApi.
*/

// Venue is what every access point provides; *Exchange implements all of it.
type Venue interface {
	Info() *ExgInfo
	HasApi(key, market string) bool
	Call(method string, params map[string]interface{}) (*HttpRes, *errs.Error)
	SetOnHost(cb func(n string) string)
	MilliSeconds() int64
	GetNetDisable() bool
	SetNetDisable(v bool)
	Close() *errs.Error
	GetAccount(id string) (*Account, *errs.Error)

	MarketCatalog
	WsRecorder
}

// MarketCatalog lists instruments and applies their precision and fee rules.
type MarketCatalog interface {
	LoadMarkets(reload bool, params map[string]interface{}) (MarketMap, *errs.Error)
	GetCurMarkets() MarketMap
	// AllMarkets returns the loaded markets of every market type. The map belongs to the venue: read-only.
	AllMarkets() MarketMap
	// CurrencyByCode returns the loaded currency of a unified code, nil when unknown.
	CurrencyByCode(code string) *Currency
	GetMarket(symbol string) (*Market, *errs.Error)
	/*
		Map the original variety ID of the exchange to a standard symbol, where year is the year where the K-line data is located
		将交易所原始品种ID映射为标准symbol，year是K线数据所在年
	*/
	MapMarket(rawID string, year int) (*Market, *errs.Error)
	CheckSymbols(symbols ...string) ([]string, []string)
	SetMarketType(marketType, contractType string) *errs.Error
	IsContract(marketType string) bool

	PrecAmount(m *Market, amount float64) (float64, *errs.Error)
	PrecPrice(m *Market, price float64) (float64, *errs.Error)
	PrecCost(m *Market, cost float64) (float64, *errs.Error)
	PrecFee(m *Market, fee float64) (float64, *errs.Error)
	PriceOnePip(symbol string) (float64, *errs.Error)

	SetFees(fees map[string]map[string]float64)
	CalculateFee(symbol, odType, side string, amount float64, price float64, isMaker bool, params map[string]interface{}) (*Fee, *errs.Error)
}

// WsRecorder records and replays the stream messages of a venue.
type WsRecorder interface {
	// SetDump Record all websocket messages to the specified file 将websocket所有消息记录到指定文件
	SetDump(path string) *errs.Error
	// SetReplay Replay all websocket messages from the specified file 从指定文件重放所有websocket消息
	SetReplay(path string) *errs.Error
	// GetReplayTo Retrieve the 13 bit timestamp of the next message to be replayed, with sys. MaxInt64 indicating no next message 获取下一个要重放的消息13位时间戳，sys.MaxInt64表示无下一个消息
	GetReplayTo() int64
	// ReplayOne Replay the next websocket message 重放下一个websocket消息
	ReplayOne() *errs.Error
	// ReplayAll Replay all recorded websocket messages 重放所有记录的websocket消息
	ReplayAll() *errs.Error
	// SetOnWsChan Trigger callback when creating a new websocket message chan 创建新websocket消息chan时触发回调
	SetOnWsChan(cb FuncOnWsChan)
}

/* ---------- market data ---------- */

type OHLCVFetcher interface {
	FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*Kline, *errs.Error)
}

type TickerFetcher interface {
	FetchTicker(symbol string, params map[string]interface{}) (*Ticker, *errs.Error)
	FetchTickers(symbols []string, params map[string]interface{}) ([]*Ticker, *errs.Error)
}

// LastPriceFetcher is implemented by venues with a cheaper source of last prices than tickers; callers use
// LastPrices, which falls back to FetchTickers.
type LastPriceFetcher interface {
	FetchLastPrices(symbols []string, params map[string]interface{}) ([]*LastPrice, *errs.Error)
}

type OrderBookFetcher interface {
	FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*OrderBook, *errs.Error)
}

// ServerClockFetcher reads the venue's own clock (milliseconds since the epoch). Callers compare it with the
// local clock around the request to get the host/venue offset, so that venue timestamps (an order book's
// TimeStamp when OrderBook.LocalStamp is false) can be judged in venue time, not in a drifting host clock.
// Venues that offer no time endpoint do not implement it and callers fall back to the local clock.
type ServerClockFetcher interface {
	FetchServerTime(params map[string]interface{}) (int64, *errs.Error)
}

type OrderBookWatcher interface {
	WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *OrderBook, *errs.Error)
	UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error
}

type OHLCVWatcher interface {
	WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *PairTFKline, *errs.Error)
	UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error
}

type TradeWatcher interface {
	WatchTrades(symbols []string, params map[string]interface{}) (chan *Trade, *errs.Error)
	UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error
}

/* ---------- account ---------- */

type BalanceFetcher interface {
	FetchBalance(params map[string]interface{}) (*Balances, *errs.Error)
}

// AccountAccessFetcher reports what the credentials may do (trade/withdraw permission, IP binding, account modes).
type AccountAccessFetcher interface {
	FetchAccountAccess(params map[string]interface{}) (*AccountAccess, *errs.Error)
}

type OrderFetcher interface {
	// FetchOrder query given order
	FetchOrder(symbol, id string, params map[string]interface{}) (*Order, *errs.Error)
	// FetchOrders Get all account orders; active, canceled, or filled. (symbol required)
	FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*Order, *errs.Error)
	// FetchOpenOrders gets open orders for one or all symbols. ParamFullSnapshot
	// includes exchange-native conditional order classes and fails unless the
	// adapter can prove the result is complete within limit.
	FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*Order, *errs.Error)
}

type PositionFetcher interface {
	// FetchPositions Get position risks (default) or account positions on all symbols
	FetchPositions(symbols []string, params map[string]interface{}) ([]*Position, *errs.Error)
	// FetchAccountPositions Get account positions on all symbols
	FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*Position, *errs.Error)
}

// IncomeFetcher queries the account ledger: funding, financing, realized pnl, commissions ...
// Rows are ascending by time: the first limit rows from since (inclusive), so callers page forward from the last
// time they saw; since <= 0 returns the latest limit rows of the venue's default range, which may be short (binance:
// the last 7 days): pass since to read further back. Rows can share a millisecond, so continue from the last time
// (not +1) and drop the rows already seen by TranID and IncomeType.
type IncomeFetcher interface {
	FetchIncomeHistory(inType string, symbol string, since int64, limit int, params map[string]interface{}) ([]*Income, *errs.Error)
}

type MyTradeWatcher interface {
	WatchMyTrades(params map[string]interface{}) (chan *MyTrade, *errs.Error)
}

type BalanceWatcher interface {
	WatchBalance(params map[string]interface{}) (chan *Balances, *errs.Error)
}

type PositionWatcher interface {
	WatchPositions(params map[string]interface{}) (chan []*Position, *errs.Error)
}

type AccountConfigWatcher interface {
	WatchAccountConfig(params map[string]interface{}) (chan *AccountConfig, *errs.Error)
}

/* ---------- trading ---------- */

type OrderTrader interface {
	CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (*Order, *errs.Error)
	CancelOrder(id string, symbol string, params map[string]interface{}) (*Order, *errs.Error)
}

type OrderEditor interface {
	EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*Order, *errs.Error)
}

/* ---------- derivatives ---------- */

// LeverageSetter changes the leverage of an instrument.
type LeverageSetter interface {
	SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error)
}

// LeverageBrackets knows the leverage tiers of instruments: max leverage and maintenance margin by notional.
type LeverageBrackets interface {
	LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error
	GetLeverage(symbol string, notional float64, account string) (float64, float64)
	CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error)
}

// LeverageBracketsIniter is an optional capability of venues that ship default leverage tiers: InitLeverageBrackets
// installs them without credentials or network, so maintenance margin can be computed offline (backtests).
type LeverageBracketsIniter interface {
	InitLeverageBrackets() *errs.Error
}

// LeverageManager covers margin-traded instruments with adjustable and tiered leverage.
type LeverageManager interface {
	LeverageSetter
	LeverageBrackets
}

// FundingFetcher covers perpetual contracts.
type FundingFetcher interface {
	FetchFundingRate(symbol string, params map[string]interface{}) (*FundingRateCur, *errs.Error)
	FetchFundingRates(symbols []string, params map[string]interface{}) ([]*FundingRateCur, *errs.Error)
	FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*FundingRate, *errs.Error)
}

type MarkPriceWatcher interface {
	WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error)
	UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error
}

/* ---------- bundles ---------- */

// DataSource is a venue that serves historical bars, the least every data vendor and trading venue has.
type DataSource interface {
	Venue
	OHLCVFetcher
}

// TradingVenue has live quotes, can read an account and trade, in any asset class.
type TradingVenue interface {
	DataSource
	TickerFetcher
	OrderBookFetcher
	BalanceFetcher
	OrderFetcher
	OrderTrader
}

// SpotExchange adds the streams a trading system needs.
type SpotExchange interface {
	TradingVenue
	OrderBookWatcher
	OHLCVWatcher
	TradeWatcher
	MyTradeWatcher
	BalanceWatcher
}

// As asserts that a venue has capability (or bundle) T, with a descriptive error otherwise.
func As[T any](v Venue) (T, *errs.Error) {
	res, ok := v.(T)
	if !ok {
		var name string
		if v != nil {
			name = v.Info().ID
		}
		return res, errs.NewMsg(errs.CodeNotSupport, "%s does not support %T", name, (*T)(nil))
	}
	return res, nil
}

type WsConn interface {
	Close() error
	WriteClose() error
	ReConnect() error
	NextWriter() (io.WriteCloser, error)
	ReadMsg() ([]byte, error)
	IsOK() bool
	GetID() int
	SetID(id int)
}

// MarketSetter is an optional capability of venues whose loaded market table can be replaced by a caller (the
// historical snapshot of a backtest). markets is adopted and indexed by the venue; every *Exchange has it.
type MarketSetter interface {
	SetMarkets(markets MarketMap)
}

// AccountDownloadCapability keeps asynchronous account export (statement/ledger files) in the adapter that owns the
// endpoint. source is a normalized export name interpreted by the adapter; callers must type-assert.
type AccountDownloadCapability interface {
	StartAccountDownload(source, account string, startMS, endMS, timestamp int64) (*HttpRes, *errs.Error)
	GetAccountDownload(source, account, downloadID string, timestamp int64) (*HttpRes, *errs.Error)
}

// ArchiveURLCapability keeps the construction of public archive file URLs (bulk historical data) in the adapter that
// owns the archive format. market is a market type, dataType the archive data kind, rawSymbol the venue's own
// instrument id and date the archive period.
type ArchiveURLCapability interface {
	BuildArchiveURL(market, dataType, rawSymbol, date string) (string, *errs.Error)
}

// MarketVersion is the market info (tick, lot, minimum order, fees, leverage, ...) a venue published for a symbol,
// effective from FromMS on.
type MarketVersion struct {
	FromMS int64
	Market *Market
}

// MarketHistoryProvider is the optional capability of a venue that can tell what its market info looked like in the
// past, the dated rule history a backtest needs (the minimum order value of 2022, the tick of 2020, ...). Exchange
// APIs mostly publish the present table only; an adapter backed by a source with history (a vendor's reference
// data, a changelog feed) implements it.
type MarketHistoryProvider interface {
	// FetchMarketHistory returns, per symbol (nil symbols = every symbol of the venue), the market info versions
	// effective at or after sinceMS (0 = all of them), ascending by FromMS. A symbol without history is absent.
	FetchMarketHistory(symbols []string, sinceMS int64, params map[string]interface{}) (map[string][]MarketVersion, *errs.Error)
}

// MyTradesFetcher is an optional adapter capability: query the account's historical
// fills (REST). symbol may be empty for exchanges that allow listing across symbols.
// Results are ascending by time. Callers must type-assert.
type MyTradesFetcher interface {
	FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*MyTrade, *errs.Error)
}

// PriceSymbolCapability exposes adapter-owned quote and identifier semantics
// for symbols that cannot be represented by generic slash-delimited markets.
type PriceSymbolCapability interface {
	PriceSymbolParts(symbol string) ([4]string, *errs.Error)
}

// SymbolScopedMarketLoader is an optional adapter capability for exchanges
// whose market metadata can only be loaded for an explicit symbol set.
// Generic callers must not infer this behavior from the market type.
type SymbolScopedMarketLoader interface {
	LoadMarketsForSymbols(reload bool, symbols []string) (MarketMap, *errs.Error)
}

// MarginModeSetter is an optional adapter capability for exchanges that can switch
// the margin mode (cross/isolated) of a contract before orders are placed.
// Callers must type-assert; exchanges without the capability simply do not implement it.
// mode is MarginCross or MarginIsolated. Setting a mode that is already active succeeds.
// Exchanges refuse the change while positions or open orders exist, and return that error.
type MarginModeSetter interface {
	SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error)
}

// OnchainExchange is an optional capability of wallet-signed (on-chain / DEX) adapters.
// Callers must type-assert; centralized exchanges do not implement it.
// Credentials map to a wallet: ApiKey = account (master) wallet address, Secret = the
// private key that signs requests (usually an approved API/agent wallet). Trading and
// market data go through the regular capability methods (OrderTrader, OHLCVFetcher ...); this interface only covers the
// operations that exist because funds are custodied by a smart contract or L1.
type OnchainExchange interface {
	// WalletAddress returns the signer wallet address derived from the secret key.
	WalletAddress() string
	// AccountAddress returns the account the signer acts for (master wallet or ApiKey).
	AccountAddress() string
	// ApproveAgent authorizes agentAddr to trade for the account. Must be signed by the master key.
	ApproveAgent(agentAddr, name string, params map[string]interface{}) (map[string]interface{}, *errs.Error)
	// TransferInternal moves funds between the venue's internal ledgers (e.g. "spot" <-> "perp").
	TransferInternal(coin string, amount float64, from, to string, params map[string]interface{}) (map[string]interface{}, *errs.Error)
	// Withdraw sends funds from the venue back to an on-chain address.
	Withdraw(coin string, amount float64, toAddr string, params map[string]interface{}) (map[string]interface{}, *errs.Error)
}

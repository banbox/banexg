package banexg

import (
	"compress/gzip"
	"encoding/gob"
	"net/http"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/shopspring/decimal"
)

type FuncFetchCurr = func(params map[string]interface{}) (CurrencyMap, *errs.Error)

type FuncFetchMarkets = func(marketTypes []string, params map[string]interface{}) (MarketMap, *errs.Error)

type FuncCalcFee = func(market *Market, curr string, maker bool, amount, price decimal.Decimal, params map[string]interface{}) (*Fee, *errs.Error)

type FuncOnWsMsg = func(client *WsClient, msg *WsMsg)

type FuncOnWsMethod = func(client *WsClient, msg map[string]string, info *WsJobInfo)

type FuncOnWsErr = func(client *WsClient, err *errs.Error)

type FuncOnWsClose = func(client *WsClient, err *errs.Error)

type FuncOnWsReCon = func(client *WsClient, connID int) *errs.Error

type FuncGetWsJob = func(client *WsClient) (*WsJobInfo, *errs.Error)

// key: acc@url#marketType@method
type FuncOnWsChan = func(key string, out interface{})

// Exchange is the base every adapter embeds: static identity (ExgInfo), live market data (MarketStore), stream
// state (WsHub), request settings, and the hooks an adapter fills in.
type Exchange struct {
	*ExgInfo
	MarketStore
	WsHub
	Hosts   *ExgHosts
	Fees    *ExgFee
	Apis    map[string]*Entry         // 所有API的路径
	Self    Venue                     // the adapter that embeds this base, set by its constructor (see HasApi)
	Has     map[string]map[string]int // market ("" all): api: HasOk/HasFail, exceptions to what Self implements
	Options map[string]interface{}    // 用户传入的配置
	Proxy   func(*http.Request) (*url.URL, error)
	onHost  func(name string) string

	Spec       VenueSpec           // venue-specific options and params, see Describe
	CredKeys   map[string]bool     // cred keys required for exchange
	Accounts   map[string]*Account // name: account
	DefAccName string              // default account name

	/* ---- REST ---- */
	HttpClient      *http.Client
	HttpTimeout     int64 // timeout in milliseconds of one http attempt whose context has no deadline; <=0 disables
	NetDisable      bool
	Retries         map[string]int // retry nums for methods
	EnableRateLimit int            // 是否启用请求速率控制:BoolNull/BoolTrue/BoolFalse
	RateLimit       int64          // 请求速率控制毫秒数，最小间隔单位
	lastRequestMS   int64          // 上次请求的13位时间戳
	clock           venueClock     // offset to the venue clock, see VenueMilliSeconds
	// ClockRejects are lower case fragments of the venue's refusals of a request timestamp; a private request whose
	// answer holds one fails with CodeClockSkew. Set by adapters.
	ClockRejects        []string
	rateM               sync.Mutex // 同步锁
	CalcRateLimiterCost FuncCalcRateLimiterCost
	MapApiError         FuncMapApiError
	RateLimitWait       func(h http.Header) (secs int64, ok bool) // 可选：响应无 Retry-After 时，由适配器从响应头给出 429/418 后的等待秒数，默认30秒
	MapRiskyError       FuncMapApiError                           // 可选：下单类请求遇 5xx 时，响应体能证明请求未执行则返回确定错误，nil 表示结果未知（默认）
	MapBodyError        FuncMapApiError                           // 业务错误在HTTP 2xx响应体内的交易所：解析响应体返回错误，nil表示成功
	GetRetryWait        func(e *errs.Error) int                   // 根据错误信息计算重试间隔秒数，<0表示无需重试

	/* ---- markets ---- */
	CareMarkets []string // markets to be fetch: spot/linear/inverse/option
	// AccountMarkets are the market types whose account state (balance, permissions, position mode) the adapter
	// reads separately: a read-only account check covers the venue by probing a session of each. Empty = the
	// default CareMarkets. Set by adapters; see Description.AccountMarkets.
	AccountMarkets []string
	// PositionModes declares the position mode capabilities (hedge trading, what a mode switch needs). Set by
	// adapters; see PositionModeCapsOf.
	PositionModes PositionModeCaps
	MarketsKey    string            // set by adapters: extra discriminator of the markets cache when something besides name/hosts/fees changes the catalog
	TimeFrames    map[string]string // map timeframe from common to specific
	CurrCodeMap   map[string]string // common code maps

	// for calling sub struct func in parent struct
	Sign            FuncSign
	Auth            FuncAuth   // REST pipeline (see Req): set it instead of Sign
	Unwrap          FuncUnwrap // optional: envelope and business error of 2xx responses
	Split           FuncSplit  // optional: query/body split, default SplitByMethod
	FetchCurrencies FuncFetchCurr
	FetchMarkets    FuncFetchMarkets
	CalcFee         FuncCalcFee
	CheckWsTimeout  func()

	/* ---- stream hooks ---- */
	OnWsMsg   FuncOnWsMsg
	OnWsClose FuncOnWsClose
	OnWsReCon FuncOnWsReCon
	OnWsChan  FuncOnWsChan

	WsDial       FuncWsDial    // optional custom stream transport; nil uses gorilla websocket
	WsDecode     FuncWsDecode  // optional frame decoder; nil passes frames on as WsMsg.Text only (DecodeWsMap parses JSON into Event/ID/Object/List)
	WsRefreshURL FuncWsURL     // optional URL refresher called before each (re)dial of the default transport
	WsMaxConns   int           // max connections per ws client; <=0 uses the default (20)
	WsMaxSubs    FuncWsMaxSubs // optional hard cap of subscriptions per connection of a market type; <=0 no cap
	WsPing       *WsPing       // optional keepalive: client heartbeat and the answer to the server's (see WsPing)
	WsSubMsgs    FuncWsSubMsgs // optional subscription protocol: enables WsClient.Subscribe/Unsubscribe, Watch and the default OnWsReCon
	WsReadLimit  time.Duration // default transport: a connection without any frame (pong included) this long is dropped and redialed; 0 = off
	WsAuth       *WsAuth       // optional login of private connections before they subscribe (needs WsSubMsgs, see WsAuth)
}

// MarketStore is the live market data of an instance. Read Markets through GetMarkets/GetMarket.
type MarketStore struct {
	Markets          MarketMap    // cache for all markets
	MarketsById      MarketArrMap // markets index by id
	Symbols          []string
	IDs              []string
	CurrenciesById   CurrencyMap                   // CurrencyMap index by id
	CurrenciesByCode CurrencyMap                   // CurrencyMap index by code
	OrderBooks       map[string]*OrderBook         // symbol: OrderBook update by wss
	MarkPrices       map[string]map[string]float64 // marketType: symbol: mark price
	OdBookLock       sync.Mutex
	MarkPriceLock    sync.Mutex
	MarketsByIdLock  sync.Mutex
	MarketsLock      sync.Mutex
	CurrByCodeLock   sync.Mutex
	CurrByIdLock     sync.Mutex
	marketsLoad      sync.Mutex  // serializes LoadMarkets of this instance
	marketsReady     atomic.Bool // set once Markets is loaded
	marketsLoading   atomic.Bool
}

// WsHub is the stream state of an instance: clients, output channels, and the message dump/replay.
type WsHub struct {
	WSClients  map[string]*WsClient           // accName@url: websocket clients
	WsOutChans map[string]interface{}         // accName@url+msgHash: chan Type
	WsChanRefs map[string]map[string]struct{} // accName@url+msgHash: symbols use this chan
	WsChecking bool

	WsCache      []*WsLog     // websocket cache logs waiting for replay/dump
	WsNextMS     int64        // timestamp of next replay log
	WsReplayTo   int64        // timestamp of latest replay log
	Clock        func() int64 // optional clock override (ms) of MilliSeconds: lets tests pin "now" for expiry/active derivations
	WsFile       *os.File     // file to replay/dump
	WsWriter     *gzip.Writer
	WsEncoder    *gob.Encoder
	WsReader     *gzip.Reader
	WsDecoder    *gob.Decoder
	WsBatchSize  int
	WsReplayFn   map[string]func(item *WsLog) *errs.Error
	wsCacheLock  sync.Mutex
	lockWSClient sync.RWMutex
	lockWsRef    sync.Mutex
	lockOutChan  sync.Mutex
	wsCheckOnce  sync.Once
	wsStopOnce   sync.Once
	wsCheckStop  chan struct{}
}

// ExgInfo is the identity and settings of a venue, see Venue.Info.
type ExgInfo struct {
	ID        string   // 交易所ID
	Name      string   // 显示名称
	Countries []string // 可用国家
	NoHoliday bool     // true表示365天全年开放
	FullDay   bool     // true表示一天24小时可交易
	Min1mHole int      // 1分钟K线空洞的最小间隔，少于此认为正常无交易而非空洞
	FixedLvg  bool     // 杠杆倍率是否固定不可修改

	DebugWS  bool // 是否输出WS调试信息
	DebugAPI bool // 是否输出API请求测试信息

	UserAgent  string            // UserAgent of http request
	ReqHeaders map[string]string // http headers for request exchange

	MarketType   string // MarketSpot/MarketMargin/MarketLinear/MarketInverse/MarketOption
	ContractType string // MarketSwap/MarketFuture
	MarginMode   string // MarginCross/MarginIsolated
	TimeInForce  string // GTC/IOC/FOK
}

// Kinds of test environment (ExgHosts.TestEnvKind).
const (
	TestKindHosts   = "hosts"   // the Test hosts differ from the production hosts (testnet, sandbox, demo hosts)
	TestKindHeader  = "header"  // the REST host is shared with production and a request header selects demo trading
	TestKindAccount = "account" // the hosts are shared and the venue serves a simulated account
)

type ExgHosts struct {
	TestNet bool
	Logo    string
	Test    map[string]string
	Prod    map[string]string
	// Variants are named host override sets layered over Prod/Test, selected by OptEnv/OptSite.
	// Keys: an environment name such as "demo", a regional site such as "eea", or
	// "<site>-<env>" for a site inside a non-production environment such as "eea-test".
	Variants map[string]map[string]string
	// TestKind declares how OptEnv "test" separates the session from production when it is not by distinct hosts
	// alone (TestKindHeader, TestKindAccount). Empty: the Test hosts must differ from Prod in at least one entry.
	TestKind string
	Www      string
	Doc      []string
	Fees     string
}

type Fee struct {
	IsMaker   bool    `json:"isMaker"` // for calculate fee
	Currency  string  `json:"currency"`
	Cost      float64 `json:"cost"` // 正数为支付的手续费，负数为返佣（maker rebate）
	QuoteCost float64 `json:"quote_cost"`
	Rate      float64 `json:"rate,omitempty"`
}

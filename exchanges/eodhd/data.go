package eodhd

import (
	"time"

	"github.com/banbox/banexg"
)

// Host key.
const HostMain = "main"

// Option and param keys specific to EODHD.
const (
	// banexg.OptExchanges is the []string of EODHD exchange codes loaded by LoadMarkets (default US).
	// OptDelisted (bool) also loads delisted tickers, marked inactive.
	OptDelisted = "Delisted"
	// banexg.OptMinIntervalMs is the minimum milliseconds between REST calls (default 60, the plan limit is 1000 requests a minute).
)

// Api names; they are also the keys of Apis.
const (
	MethodEOD          = "eod"
	MethodIntraday     = "intraday"
	MethodRealtime     = "realtime"
	MethodDividends    = "dividends"
	MethodSplits       = "splits"
	MethodFundamentals = "fundamentals"
	MethodExchanges    = "exchanges"
	MethodSymbolList   = "symbolList"
	MethodExchangeInfo = "exchangeInfo"
)

var apiPaths = map[string]string{
	MethodEOD:          "eod/{id}",
	MethodIntraday:     "intraday/{id}",
	MethodRealtime:     "real-time/{id}",
	MethodDividends:    "div/{id}",
	MethodSplits:       "splits/{id}",
	MethodFundamentals: "fundamentals/{id}",
	MethodExchanges:    "exchanges-list/",
	MethodSymbolList:   "exchange-symbol-list/{id}",
	MethodExchangeInfo: "v2/exchange-details/{id}",
}

// apiCosts are the API call costs per request (docs: api-limits); the minute limit counts requests, not calls.
var apiCosts = map[string]float64{MethodIntraday: 5, MethodFundamentals: 10}

const (
	dayMS        = int64(24 * 3600 * 1000)
	defLimit     = 100
	quoteChunk   = 50 // symbols per real-time request
	firstDate    = "1900-01-01"
	intradayFrom = int64(1072915200) // 2004-01-01 UTC, the earliest US 1m data
	maxEmptyWins = 4                 // empty intraday windows tolerated while paging backwards
)

// timeFrames maps banexg timeframes to the interval of /intraday, or the period of /eod (d, w, m).
var timeFrames = map[string]string{"1m": "1m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "1h", "1d": "d", "1w": "w", "1M": "m"}

// intradayDays is the maximum range of one /intraday request in days; timeframes not listed come from /eod.
// 15m and 30m are in the official Python library and answer live; their range limit is undocumented (2 years worked).
var intradayDays = map[string]int{"1m": 120, "5m": 600, "15m": 600, "30m": 600, "1h": 7200}

// exchange maps an EODHD exchange code (the part after the dot of EODHD ids) to its exchange in the root MIC table,
// which gives the symbol suffix and the time zone. Codes were checked against the EODHD exchange list
// (https://eodhd.com/list-of-stock-markets); MI, SG, NZ, BSE and TSE only appear in third party copies of it.
// EODHD names the operating MIC BMEX for MC and XKRX for KQ, the listed segments XMAD and XKOS are the exact venues.
type exchange struct {
	code string
	mic  string // "US" holds many MICs: XNYS stands for the suffix and zone, the MIC of a listing comes from usMICs
	*banexg.MicInfo
}

var exchanges = []exchange{
	{code: "US", mic: "XNYS"}, {code: "TO", mic: "XTSE"}, {code: "V", mic: "XTSX"}, {code: "NEO", mic: "NEOE"},
	{code: "MX", mic: "XMEX"}, {code: "SA", mic: "BVMF"}, {code: "BA", mic: "XBUE"}, {code: "LSE", mic: "XLON"},
	{code: "XETRA", mic: "XETR"}, {code: "F", mic: "XFRA"}, {code: "PA", mic: "XPAR"}, {code: "AS", mic: "XAMS"},
	{code: "BR", mic: "XBRU"}, {code: "LS", mic: "XLIS"}, {code: "MC", mic: "XMAD"}, {code: "MI", mic: "XMIL"},
	{code: "SW", mic: "XSWX"}, {code: "ST", mic: "XSTO"}, {code: "HE", mic: "XHEL"}, {code: "CO", mic: "XCSE"},
	{code: "OL", mic: "XOSL"}, {code: "VI", mic: "XWBO"}, {code: "WAR", mic: "XWAR"}, {code: "TA", mic: "XTAE"},
	{code: "JSE", mic: "XJSE"}, {code: "HK", mic: "XHKG"}, {code: "SHG", mic: "XSHG"}, {code: "SHE", mic: "XSHE"},
	{code: "TSE", mic: "XTKS"}, {code: "KO", mic: "XKRX"}, {code: "KQ", mic: "XKOS"}, {code: "TW", mic: "XTAI"},
	{code: "TWO", mic: "ROCO"}, {code: "SG", mic: "XSES"}, {code: "KLSE", mic: "XKLS"}, {code: "BK", mic: "XBKK"},
	{code: "JK", mic: "XIDX"}, {code: "NSE", mic: "XNSE"}, {code: "BSE", mic: "XBOM"}, {code: "AU", mic: "XASX"},
	{code: "NZ", mic: "XNZE"},
}

var (
	byCode   = make(map[string]*exchange)
	bySuffix = make(map[string]*exchange)
)

func init() {
	for i := range exchanges {
		ex := &exchanges[i]
		if ex.MicInfo = banexg.MicOf(ex.mic); ex.MicInfo == nil {
			panic("eodhd: MIC " + ex.mic + " is not in the root table")
		}
		byCode[ex.code], bySuffix[ex.Suffix] = ex, ex
	}
}

// usMICs maps the Exchange field of US listings to MICs.
var usMICs = map[string]string{"NASDAQ": "XNAS", "NYSE": "XNYS", "NYSE ARCA": "ARCX", "NYSE MKT": "XASE", "BATS": "BATS",
	"OTCQX": "OTCM", "OTCQB": "OTCM", "OTCCE": "OTCM", "PINK": "OTCM", "OTCGREY": "OTCM"}

// assetTypes maps the Type of listings to asset classes; other types (funds, warrants, notes ...) are not loaded.
var assetTypes = map[string]string{"Common Stock": banexg.AssetStock, "Preferred Stock": banexg.AssetStock, "ETF": banexg.AssetETF, "INDEX": banexg.AssetIndex}

var utc = time.UTC

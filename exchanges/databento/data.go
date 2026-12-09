package databento

// Host key. The Historical API lives under one gateway; the version is part of the path.
const HostRest = "rest"

// Option and param keys specific to Databento.
const (
	// banexg.OptFeed is the default dataset code (default DefDataset); banexg.ParamFeed overrides it per call.
	// banexg.OptProducts lists the product codes (["ES","NQ"]) that LoadMarkets loads: a whole dataset has too many instruments.
	// banexg.OptMinIntervalMs is the minimum milliseconds between REST calls (default 50: metadata requests are limited to 20/s).
	// ParamRule selects the continuous roll rule of FetchMainContract: RuleVolume (default), RuleOpenInterest or RuleCalendar.
	ParamRule = "rule"
)

// Continuous symbol roll rules: ES.v.0 is the contract with the largest volume the day before.
const (
	RuleVolume       = "v"
	RuleOpenInterest = "n"
	RuleCalendar     = "c"
)

const (
	MethodGetRange     = "getRange"
	MethodDatasetRange = "getDatasetRange"
	MethodGetCost      = "getCost"
	MethodResolve      = "resolve"
)

const (
	DefDataset = "GLBX.MDP3" // CME Globex, history from 2010-06

	apiVersion  = "v0"
	nsPerMs     = 1_000_000
	pxScale     = 1e9 // prices are fixed point integers of 1e-9
	dayMS       = 24 * 3600 * 1000
	defLimit    = 100 // bars returned when neither since nor limit is given
	defSettles  = 30  // trading days returned by FetchSettlements without since and limit
	defDefDays  = 4   // days of definitions read back from the end of the data
	maxWidens   = 6   // times a latest-N window is tripled before giving up
	symbolsMax  = 2000
	undefTsText = "18446744073709551615" // u64::MAX, the null timestamp
	undefQty    = 1<<31 - 1              // the null stat quantity of DBN v1/v2 (v3 uses i64::MAX)
	classFuture = "F"                    // instrument_class of outright futures
)

// Statistics schema stat_type values used here.
const (
	statOpening    = 1
	statSettlement = 3
	statOpenInt    = 9
)

// timeFrames maps a banexg timeframe to the Databento OHLCV schema.
var timeFrames = map[string]string{"1s": "ohlcv-1s", "1m": "ohlcv-1m", "1h": "ohlcv-1h", "1d": "ohlcv-1d"}

const monthCodes = "FGHJKMNQUVXZ" // futures month letters, January to December

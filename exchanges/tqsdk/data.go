package tqsdk

import "time"

// cst is China Standard Time, the time zone of all exchange sessions and trading days.
var cst = time.FixedZone("CST", 8*3600)

// Host keys (Exchange.Hosts) and API method names.
const (
	HostAuth    = "auth"    // OAuth token service
	HostNs      = "ns"      // name service: returns the market data websocket url
	HostSymbols = "symbols" // static contract list
	HostFiles   = "files"   // broker list (trading gateway urls) and holiday calendar
	HostMd      = "md"      // optional market data websocket url; empty = discover through the name service
)

const (
	MethodToken      = "token"
	MethodNs         = "ns"
	MethodSymbols    = "symbols"
	MethodHolidays   = "holidays"
	MethodBroker     = "broker"
	MethodAddAccount = "addAccount"
)

// Credential extras and options (not part of the root package).
const (
	// DataBrokerID is the account Creds key holding the futures broker id, e.g. "H海通期货", "simnow" or "快期模拟".
	DataBrokerID = "broker_id"
	// DataAppID / DataSystemInfo carry the pre-generated CTP penetration-supervision (看穿式监管) client info.
	DataAppID      = "client_app_id"
	DataSystemInfo = "client_system_info"
	// BrokerSim is the broker id of the Shinny simulated account; it needs no futures credentials.
	BrokerSim = "快期模拟"
	// OptWithExpired keeps delisted contracts in LoadMarkets (they are dropped by default).
	OptWithExpired = "WithExpired"
)

// ParamOrderPriceType selects the CFFEX-only price types of an order: "BEST" (best price) or "FIVELEVEL" (five levels).
const ParamOrderPriceType = "orderPriceType"

const (
	classFuture    = "FUTURE"
	classOption    = "FUTURE_OPTION"
	classCont      = "FUTURE_CONT"
	classIndex     = "FUTURE_INDEX"
	contPrefixMain = "KQ.m@"
	contPrefixIdx  = "KQ.i@"
)

// maxBars is the longest kline series a chart can hold.
const maxBars = 10000

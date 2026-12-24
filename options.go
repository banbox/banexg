package banexg

const (
	OptProxy         = "Proxy"
	OptApiKey        = "ApiKey"
	OptApiSecret     = "ApiSecret"
	OptPassword      = "Password"
	OptUID           = "UID" // account/user id for venues that need one besides the key (e.g. broker account id)
	OptAccCreds      = "Creds"
	OptAccName       = "AccName"
	OptNoTrade       = "NoTrade"
	OptUserAgent     = "UserAgent"
	OptReqHeaders    = "ReqHeaders"
	OptCareMarkets   = "CareMarkets"
	OptSymbols       = "Symbols" // adapters that list a chosen symbol set (not the whole catalog): such loads bypass the shared markets cache
	OptMarketType    = "MarketType"
	OptContractType  = "ContractType"
	OptTimeInForce   = "TimeInForce"
	OptRetries       = "Retries"
	OptWsConn        = "WsConn"
	OptDebugWs       = "DebugWs"
	OptDebugApi      = "DebugApi"
	OptApiCaches     = "ApiCaches"
	OptFees          = "Fees"
	OptDumpPath      = "DumpPath"
	OptDumpBatchSize = "DumpBatchSize"
	OptReplayPath    = "ReplayPath"
	OptEnv           = "Env"           // "" (production), "test", or an exchange environment such as "demo"
	OptSite          = "Site"          // regional site of the account, e.g. okx: eea/us, bybit: eu/tr/kz
	OptHosts         = "Hosts"         // map of host key to url, overrides any built-in host
	OptProducts      = "Products"      // []string: futures product roots to list
	OptExchanges     = "Exchanges"     // []string of ISO MIC codes to list
	OptFeed          = "Feed"          // market data feed / dataset
	OptMinIntervalMs = "MinIntervalMs" // int: minimum milliseconds between REST requests
	OptRefreshToken  = "RefreshToken"
	OptOnToken       = "OnToken" // FuncOnToken: called when the venue issues a new token
	OptAssets        = "Assets"  // []string of Asset* classes to list
	OptToken         = "Token"   // access token, see Credential.Token
	OptHttpTimeout   = "HttpTimeout"
	OptRecvWindow    = "RecvWindow"
	OptTimeSync      = "TimeSync" // bool, default true: measure the venue clock for request timestamps (see VenueMilliSeconds)
)

// DefaultTimeSync is what OptTimeSync is when an exchange does not set it. Test support turns it off (banexgtest)
// so that offline tests never read a real venue clock.
var DefaultTimeSync = true

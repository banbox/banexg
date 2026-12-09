package ig

import "github.com/banbox/banexg"

// Host key: REST gateway of the environment (Lightstreamer endpoints come from the login response).
const HostRest = "rest"

// Adapter specific params of CreateOrder / FetchOHLCV (documented in readme.md).
const (
	ParamForceOpen      = "forceOpen"      // true opens a new deal even if an opposite one exists (hedge), false nets
	ParamGuaranteedStop = "guaranteedStop" // guaranteed stop (needs stopLossPrice or stopDistance)
)

// Option keys read from Exchange.Options.
const (
	OptUsername    = "Username"        // login identifier, also a key of the account's Creds
	OptEncrypt     = "EncryptPassword" // true sends the password RSA encrypted (required in some regions)
	OptOAuth       = "OAuth"           // true logs in with POST /session v3 (OAuth tokens) instead of v2 (CST tokens)
	OptEpics       = "Epics"           // epics to load as markets
	OptSearchTerms = "SearchTerms"     // market search terms whose results are loaded as markets
	OptNavNodes    = "NavNodes"        // market navigation node ids whose subtree is loaded as markets
)

const (
	MethodLogin     = "login"
	MethodLoginV3   = "loginV3"
	MethodRefresh   = "refresh"
	MethodEncKey    = "encryptionKey"
	MethodSwitchAcc = "switchAccount"
	MethodAccounts  = "accounts"
	MethodMarkets   = "markets"
	MethodSearch    = "search"
	MethodNav       = "navigation"
	MethodPrices    = "prices"
	MethodPositions = "positions"
	MethodOpenPos   = "openPosition"
	MethodClosePos  = "closePosition"
	MethodEditPos   = "editPosition"
	MethodWorking   = "workingOrders"
	MethodOpenWork  = "openWorking"
	MethodEditWork  = "editWorking"
	MethodDelWork   = "deleteWorking"
	MethodConfirms  = "confirms"
)

// IG order and deal enums.
const (
	odMarket = "MARKET"
	odLimit  = "LIMIT"
	odStop   = "STOP"

	tifFillOrKill  = "FILL_OR_KILL"
	tifExecElim    = "EXECUTE_AND_ELIMINATE"
	tifGoodCancel  = "GOOD_TILL_CANCELLED"
	tifGoodDate    = "GOOD_TILL_DATE"
	dealAccepted   = "ACCEPTED"
	dealRejected   = "REJECTED"
	confirmDeleted = "DELETED"
	expiryNone     = "-"
)

var (
	// timeFrameMap maps banexg timeframes to IG price resolutions.
	timeFrameMap = map[string]string{
		"1s": "SECOND", "1m": "MINUTE", "2m": "MINUTE_2", "3m": "MINUTE_3", "5m": "MINUTE_5",
		"10m": "MINUTE_10", "15m": "MINUTE_15", "30m": "MINUTE_30", "1h": "HOUR", "2h": "HOUR_2",
		"3h": "HOUR_3", "4h": "HOUR_4", "1d": "DAY", "1w": "WEEK", "1M": "MONTH",
	}

	// priceComps maps the FetchOHLCV `price` param to the component of an IG price point.
	priceComps = map[string]string{"mid": "mid", "bid": "bid", "ask": "ask", "last": "last"}

	// odTypeIn maps banexg order types to IG working order types (market orders open deals directly).
	odTypeIn = map[string]string{
		banexg.OdTypeMarket: odMarket, banexg.OdTypeLimit: odLimit,
		banexg.OdTypeStopMarket: odStop,
	}
	odTypeOut = map[string]string{odLimit: banexg.OdTypeLimit, odStop: banexg.OdTypeStopMarket}

	// epicAliases maps the instrument token of an epic (third dotted part) to the ticker-style base used in
	// symbols of index/commodity CFDs, matching the oanda / ctrader naming (US500, DE40, XAU/USD).
	epicAliases = map[string]string{
		"SPTRD": "US500", "DOW": "US30", "NASDAQ": "US100", "RUSSELL": "US2000", "FTSE": "UK100",
		"DAX": "DE40", "CAC": "FR40", "ASX": "AU200", "NIKKEI": "JP225", "HANGSENG": "HK50",
		"CFDGOLD": "XAU", "CFDSILVER": "XAG",
	}
)

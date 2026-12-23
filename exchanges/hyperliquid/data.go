package hyperliquid

import "github.com/banbox/banexg"

const (
	HostRest = "rest"
	HostWs   = "ws"
)

// REST methods: all Hyperliquid REST calls are POST /info or POST /exchange.
const (
	MethodInfo      = "info"      // light info queries (rate weight 2)
	MethodInfoHeavy = "infoHeavy" // other info queries (rate weight 20)
	MethodExchange  = "exchange"  // signed actions
)

// Options and call parameters specific to Hyperliquid.
const (
	// OptVaultAddress makes all signed actions act for this vault / sub-account address.
	OptVaultAddress = "VaultAddress"
	// OptExpiresAfter is a window in milliseconds; signed actions are rejected by the exchange
	// when they arrive later than now+window (not supported by user-signed actions).
	OptExpiresAfter = "ExpiresAfter"

	ParamVaultAddress = "vaultAddress" // per-call override of OptVaultAddress
	ParamExpiresAfter = "expiresAfter" // per-call absolute expiry timestamp in ms
	ParamGrouping     = "grouping"     // order grouping: na (default), normalTpsl, positionTpsl
	ParamDex          = "dex"          // perp dex name for clearinghouseState (default main dex "")
	ParamInternal     = "internal"     // Withdraw: send to another Hyperliquid address (usdSend)
)

// spec documents the venue controls. Credentials: Secret = signing key (hex), ApiKey = account address when the
// key is an API (agent) wallet.
var spec = banexg.VenueSpec{
	Options: []banexg.ParamDoc{
		{Key: OptVaultAddress, Doc: "vault / sub-account address all signed actions act for, per account entry or top level"},
		{Key: OptExpiresAfter, Doc: "signed actions are rejected when they arrive later than now+window (ms)"},
	},
	Params: map[string][]banexg.ParamDoc{
		banexg.ApiCreateOrder: {
			{Key: banexg.ParamClientOrderId, Doc: "0x followed by 32 hex chars"},
			{Key: banexg.ParamSlippage, Doc: "price band of market orders, default 0.05"},
			{Key: ParamGrouping, Doc: "na (default), normalTpsl, positionTpsl"},
			{Key: ParamVaultAddress, Doc: "per call override of option VaultAddress"},
			{Key: ParamExpiresAfter, Doc: "absolute expiry of the signed action, unix ms"},
		},
		"SetMarginMode":          {{Key: banexg.ParamLeverage, Doc: "required when the current leverage of the symbol is unknown"}},
		banexg.ApiFetchBalance:   {{Key: ParamDex, Doc: "perp dex name, default the main dex"}},
		banexg.ApiFetchPositions: {{Key: ParamDex, Doc: "perp dex name, default the main dex"}},
		banexg.ApiWithdraw:       {{Key: ParamInternal, Doc: "true sends USDC to another Hyperliquid account"}},
	},
}

const (
	defSlippage = 0.05
	// price/size rules: max 5 significant figures, max (maxDecimals - szDecimals) decimals
	maxPriceSigFigs = 5
	maxDecimalsPerp = 6
	maxDecimalsSpot = 8
	spotAssetBase   = 10000
	minOrderValue   = 10.0 // USDC
	candleCap       = 5000 // candleSnapshot only serves the most recent 5000 candles
	fundingPageCap  = 500
	usdc            = "USDC"
)

var timeFrameMap = map[string]string{
	"1m": "1m", "3m": "3m", "5m": "5m", "15m": "15m", "30m": "30m",
	"1h": "1h", "2h": "2h", "4h": "4h", "8h": "8h", "12h": "12h",
	"1d": "1d", "3d": "3d", "1w": "1w", "1M": "1M",
}

var tifMap = map[string]string{
	"": "Gtc", "GTC": "Gtc", "IOC": "Ioc", "ALO": "Alo", // "": post only, see ParseOrderOpts
}

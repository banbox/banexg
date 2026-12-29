[中文](readme.cn.md)

# BanExg
One Go API for market data and trading across crypto exchanges and DEXs, stock and futures brokers, forex/CFD brokers and data vendors. 41 registered venues, no CGO.

[![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/banbox/banexg)

## Supported venues
| Market | Venues |
| --- | --- |
| Crypto CEX | `binance` `okx` `bybit` `bitget` `gate` `kucoin` `mexc` `htx` `kraken` `coinbase` `bingx` `cryptocom` `deribit` `backpack` |
| Crypto DEX | `hyperliquid` `aster` `lighter` `paradex` `extended` `grvt` `edgex` `pacifica` `dydx` |
| Stocks / ETFs (brokers) | `alpaca` (US) `longbridge` (HK/US) `tiger` `webull` `kis` (Korea) `zerodha` (India) `saxo` |
| Futures | `tradovate` (CME etc.) `tqsdk` (China) `zerodha` (India) `china` (local China futures rules, no network) |
| Forex / CFD | `oanda` `ctrader` `ig` `saxo` |
| Bonds and rates (data only) | `ustreasury` |
| Data only | `massive` (US stocks) `eodhd` (global EOD) `tushare` (China A-shares) `databento` (futures history) |

What each venue can do (market data, websockets, trading, positions, funding, archives ...), its markets, credentials and test environment: **[docs/support.md](docs/support.md)**.

> **Verification status.** Most private and trading APIs have **not** been verified against the real venue; they are tested offline.
> Orders have been exercised on a test environment only for `binance` (spot), `okx` (spot), `gate` (USDT perpetual), `deribit`, `alpaca` (paper) and `saxo` (SIM forex).
> `paradex` and `dydx` are partly verified. Check [docs/support.md](docs/support.md) and test with small size before relying on any venue.

Also: multiple accounts per instance, websocket auto-reconnect with resubscription, websocket dump and replay for backtesting.

## Install
```sh
go get github.com/banbox/banexg
```
Create venues through the `bex` registry; each adapter lives in `exchanges/<name>/`.

## Quickstart

### Read klines
```go
package main

import (
	"fmt"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/bex"
)

func main() {
	// NewAs fails if the venue lacks the capability
	exg, err := bex.NewAs[banexg.DataSource]("binance", map[string]interface{}{
		banexg.OptMarketType: banexg.MarketLinear, // USD-M futures; default is spot
	})
	if err != nil {
		panic(err)
	}
	defer exg.Close()
	bars, err := exg.FetchOHLCV("ETH/USDT:USDT", "1d", 0, 10, nil)
	if err != nil {
		panic(err)
	}
	for _, k := range bars {
		fmt.Println(k.Time, k.Open, k.High, k.Low, k.Close, k.Volume) // Time: UTC ms
	}
}
```

### Capabilities
Every venue is a `banexg.Venue` (identity, market and currency catalogue `AllMarkets`/`CurrencyByCode`, precision and fees, record/replay). Everything else is a small optional interface that an adapter implements only when it really can (`OrderTrader`, `PositionFetcher`, `FundingFetcher`, `OrderBookWatcher`, `AccountDownloadCapability`, `ArchiveURLCapability`, `MarketHistoryProvider` ...); there is no all-in-one interface. Assert what you need: `f, ok := v.(banexg.FundingFetcher)`, `banexg.As[T](v)` or `bex.NewAs[T](name, opts)`. `banexg.LastPrices(v, symbols, params)` uses the venue's `LastPriceFetcher` and falls back to its tickers.

### Place an order
```go
exg, err := bex.NewAs[banexg.TradingVenue]("binance", map[string]interface{}{
	banexg.OptEnv:       "test", // test environment: use testnet keys
	banexg.OptApiKey:    os.Getenv("API_KEY"),
	banexg.OptApiSecret: os.Getenv("API_SECRET"),
})
if err != nil {
	panic(err)
}
defer exg.Close()
order, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 0.001, 50000,
	map[string]interface{}{
		banexg.ParamClientOrderId: "demo-1",
		banexg.ParamPostOnly:      true,
	})
switch {
case err == nil:
	fmt.Println(order.ID, order.Status)
case err.Code == errs.CodeExecutionUnknown:
	// The order MAY exist. Do not resend: look it up first.
	open, qErr := exg.FetchOpenOrders("BTC/USDT", 0, 100, nil)
	fmt.Println(open, qErr) // not listed does not prove it was never filled: check FetchOrders / positions too
default:
	fmt.Println(err.Short())
}
```

### Discover venues and their options
```go
// venues that can trade stocks; no instance or credentials needed
for _, e := range bex.Find[banexg.OrderTrader](banexg.AssetStock) {
	fmt.Println(e.Name)
}
fmt.Println(bex.Supports[banexg.FundingFetcher]("hyperliquid"))

info, err := bex.Describe("alpaca")
if err != nil {
	panic(err)
}
fmt.Println(info.Capabilities, info.Creds, info.TimeFrames)
for _, o := range info.Options { // constructor options of this venue
	fmt.Println(o.Key, o.Doc)
}
for _, p := range info.Params[banexg.ApiCreateOrder] { // extra params of this method
	fmt.Println(p.Key, p.Doc)
}
```

### Venue-specific options, params and capabilities
Options go in the constructor map, per-call settings in `params`. Capabilities only some venues have are separate interfaces: type-assert them.
```go
exg, err := bex.NewAs[banexg.TradingVenue]("alpaca", map[string]interface{}{
	banexg.OptEnv:  "test",
	banexg.OptFeed: "iex", // listed by Describe("alpaca")
})
if err != nil {
	panic(err)
}
bars, err := exg.FetchOHLCV("AAPL.US", "1h", 0, 10, map[string]interface{}{banexg.ParamFeed: "iex"})
fmt.Println(len(bars), err)

if w, ok := exg.(banexg.OHLCVWatcher); ok {
	ch, err := w.WatchOHLCVs([][2]string{{"AAPL.US", "1m"}}, nil)
	if err == nil {
		fmt.Println(<-ch)
	}
}
if s, ok := exg.(banexg.MarginModeSetter); ok { // false for alpaca
	_, err = s.SetMarginMode("BTC/USDT:USDT", banexg.MarginIsolated, nil)
}
```

## Conventions

### Symbols
Always use unified symbols; `LoadMarkets` lists them and `GetMarket(symbol)` returns precision and limits.

| Asset | Format | Examples |
| --- | --- | --- |
| Crypto spot | `BASE/QUOTE` | `BTC/USDT` |
| Perpetual | `BASE/QUOTE:SETTLE` | `BTC/USDT:USDT` (linear), `BTC/USD:BTC` (inverse) |
| Dated future / option | `...-YYMMDD[-STRIKE-C\|P]` | `BTC/USD:BTC-261225`, `BTC/USD:BTC-270129-105000-C` |
| Stocks / ETFs | `CODE.MARKET` | `AAPL.US`, `0700.HK`, `600519.SH`, `005930.KS`, `RELIANCE.NS` |
| Exchange futures | product + contract month | `ES2612` (tradovate, databento), `rb2701` (China) |
| Forex / CFD | `BASE/QUOTE` | `EUR/USD`, `XAU/USD` |
| Bonds | CUSIP | `912810QX9` (FRED series ids such as `DGS10` for rate history) |

### Credentials and environments
* Options: `OptApiKey`, `OptApiSecret`, `OptPassword` (passphrase), `OptUID` (account id), `OptToken` (access token). Which ones a venue needs: `bex.Describe(name).Creds` (there `Secret` is `OptApiSecret`) and [docs/support.md](docs/support.md). Wallet-signed DEXs take a private key as `OptApiSecret`.
* Several accounts: `OptAccCreds: map[string]map[string]interface{}{"a1": {"ApiKey": "..", "ApiSecret": ".."}}`, default chosen by `OptAccName`, per call by `params[banexg.ParamAccount]`.
* `OptNoTrade: true` blocks trading requests (read-only account).
* `OptEnv: "test"` selects the venue's testnet / paper / demo. Not every venue has one, and those without reject it: see the table in [docs/support.md](docs/support.md). A venue declares how the test session is kept apart from production (`Description.TestKind`: `hosts`, `header` for demo trading on the production REST host, or `account` for a simulated account); one that declares nothing fails with `SandboxNotSupport` and never falls back to production hosts.
* Other common options: `OptProxy`, `OptMarketType` (`MarketSpot/MarketMargin/MarketLinear/MarketInverse/MarketOption`), `OptContractType` (`MarketSwap/MarketFuture`), `OptTimeInForce`, `OptFees`, `OptHttpTimeout`.

### Orders
* Types: `market`, `limit`, `stop_market`, `stop_limit`, `take_profit_market`, `take_profit_limit`, `trailing_stop_market` (`banexg.OdType*`); sides `buy` / `sell`. No venue supports all of them.
* `*_market` types ignore the price; `limit` and `*_limit` require it. Post-only is `ParamPostOnly`, not an order type.
* Default time in force is `DAY` for stocks, ETFs and futures, otherwise `GTC`.
* A shared option a venue cannot express returns an error; it is not silently dropped. Params an adapter does not know are usually sent to the venue as is.

| Param (`banexg.Param...`) | Meaning |
| --- | --- |
| `ClientOrderId`, `TimeInForce`, `PostOnly`, `ReduceOnly` | usual order flags; client id formats differ per venue |
| `PositionSide`, `MarginMode`, `PositionId` | hedge mode side, cross/isolated, forex/CFD position to close |
| `TriggerPrice`, `TriggerBy`, `TriggerDirection` | trigger orders (`TriggerBy*`: last, mark, index ...) |
| `StopLossPrice`, `TakeProfitPrice`, `StopLossDistance`, `TakeProfitDistance` | protective orders |
| `TrailingDistance` (price), `CallbackRate` (percent), `ActivationPrice` | trailing stops |
| `Cost`, `Slippage` (0.01 = 1%), `PriceBound` | market order by quote amount, price protection |
| `GoodTillDate` (UTC ms), `Session` | stock/futures expiry and trading session |

`take_profit_*` is always a take-profit trigger and `stop_*` a stop trigger.

### Trading rules, fees, margin and calendars
What differs between markets is per-instrument metadata, so callers never branch on venue names. The zero value always means "unknown", never "no restriction".

| Field / interface | Meaning |
| --- | --- |
| `Market.Rules` (`*TradeRules`) | `SellLockDays` (T+N), `ShortSell`, `PriceLimit` with `LimitUpPct/LimitDownPct`, `OddLot`, `MinBuyQty/BuyQtyStep`, `CloseMode` (today/yesterday closing), `SettleDays`, `Delivery`, `StampDuty/TransferFee` |
| `Market.FeeSpec` (`*FeeSpec`) | Structured fees: by notional / per unit / per contract / per order, open, close and close-today rates, minimum, currency; `Market.MakerTaker()` tells zero from unknown |
| `Market.MarginSpec` (`*MarginSpec`) | Long/short initial and maintenance margin rates, margin amount per contract |
| `Market.ExgReal` / `ListingMIC()`, `Market.Product`, `Market.Calendar` | ISO 10383 MIC of the listing exchange on every adapter (empty: OTC, crypto, vendor indexes), product root of derivatives in the exchange's spelling (`Underlying` of a listed future is the same string), exchange calendar followed |
| `StockSpec.LotSize`, `Precision.Amount` | Stock amounts are shares: `Precision.Amount` is the share step (not the board lot), `LotSize` the board lot, `Rules.MinBuyQty/BuyQtyStep` the minimum and increment of buys, `Rules.OddLot` what may be done with odd quantities; `Market.CheckBoardLot` |
| `ParamQuoteOnly`, `ParamSettledCash`, `ParamUpdateSpeed` | Neutral hints a caller may pass to every venue: applied where the venue has the behaviour, never sent elsewhere |
| `CalendarProvider`, `CalendarSpanProvider` | Trading calendar (contract in `asset_session.go`: sessions under the day they settle in, ascending, unique) and the date range the source really knows |
| `PriceLimitFetcher`, `Ticker.UpperLimit/LowerLimit` | Daily limit-up / limit-down prices |
| `FundamentalsFetcher` | Statements and valuation; `FinReport.Items` uses the standard names of `fin_dict.go` (`banexg.Fin*`) |

Published exchange rules (China A-share boards, China futures exchanges, Hong Kong, US) live in `exchange_rules.go` and are merged in when markets load; each adapter's readme lists what it fills.

### Errors
Calls return `*errs.Error` (nil on success); branch on `err.Code`. Keep it typed: assigning a nil `*errs.Error` to an `error` variable makes that variable non-nil.

| Code (`errs.Code...`) | Meaning |
| --- | --- |
| `ExecutionUnknown` | a trading request got no confirmation (timeout, network failure, 5xx). **Do not blindly resend**; reconcile by client order id first (`docs/error_codes.md`). The library does not retry it. |
| `NotSupport`, `ParamInvalid`, `ParamRequired` | the venue cannot do this, or a bad argument |
| `CredsRequired`, `Unauthorized`, `NoTrade` | credentials missing or rejected, read-only account |
| `RateLimit`, `TemporarilyBanned` | slow down |
| `InsufficientFunds`, `InsufficientMargin`, `OrderRejected`, `OrderNotFound`, `PrecisionViolation` | order outcomes |
| `ClockSkew` | the venue refused the request time (not executed); synchronise the host clock |
| `SandboxNotSupport` | no test environment for this |

Round with `PrecPrice` / `PrecAmount` before ordering. Venue-native fields are in each result's `Info` (`Info.Get("key")`, `Info.Map()`, `Info.Raw()`).

## More
* [docs/support.md](docs/support.md): support matrix; `exchanges/<name>/`: venue readme with symbols, params and limits
* [docs/execution.md](docs/execution.md): optional live execution checks
* [docs/contribute.md](docs/contribute.md): contributing; [docs/exg_roadmap.md](docs/exg_roadmap.md): roadmap

## Contact
Email: `anyongjin163@163.com`  
WeChat: `phiilo_null`

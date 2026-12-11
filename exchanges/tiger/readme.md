# tiger

Tiger Brokers Open API (HTTP only): US, HK, A-share (Stock Connect) and SG stocks/ETFs.
Docs: https://docs.itigerup.com/ .

```go
exg, err := bex.New("tiger", map[string]interface{}{
    banexg.OptApiKey: "<tiger_id>", banexg.OptApiSecret: "<RSA private key: PEM, base64 DER or file path>",
    banexg.OptUID: "<account number>",                  // optional, default: first account of the tiger id
    banexg.OptExchanges: []string{"XNAS", "XHKG"},      // MICs of the markets to list (default US)
    // banexg.OptSymbols: []string{"AAPL.US", "0700.HK"}, // load only these, with full contract details
    // banexg.OptSite: "us",                            // TradeUP gateway openapi.tradeup.com
    // banexg.OptToken: "<token>",                      // HK licence token
    // tiger.OptGrabQuote: true,                        // claim market data access (see below)
})
```

## Credentials and options

Register as a developer in the Tiger developer centre to get the `tiger_id` and upload an RSA key.

| Option | Meaning |
|---|---|
| `ApiKey` | `tiger_id` |
| `ApiSecret` | RSA private key, PKCS#1 or PKCS#8 PEM, bare base64 DER, or a file path (PKCS#8 recommended) |
| `UID` | account number (paper accounts included); param `account_id` overrides per call |
| `Token` | HK licence token (optional) |
| `Exchanges` | MICs whose markets are listed: US (XNYS, XNAS...), XHKG, XSHG/XSHE, XSES; default US |
| `Symbols` | load full contract details of these symbols only |
| `DeviceId`, `Lang`, `GrabQuote` | `device_id`, request language (default `en_US`), claim quote permission |
| `Hosts` | `{"api": url}` overrides the gateway |

No sandbox host (`Env: "test"` does not work): paper trading uses a paper account on the normal gateway.

## Features

Supported: markets, tickers, order book (needs the depth permission), OHLCV, balance, positions (stocks only), create /
edit / cancel / query orders, trading calendar (see Calendar below), corporate actions (splits,
dividends).
Not supported: push streams (no `Watch*`), options/futures/warrants/funds/forex, fundamentals, fill history,
algo/OCA/bracket orders, AU/NZ markets, OAuth2 login.

## Symbols

| Market | banexg symbol | Tiger `symbol` (= `Market.ID`) |
|---|---|---|
| US | `AAPL.US`, index `.DJI.US` | `AAPL`, `.DJI` (indices are listed with `Active=false`) |
| HK | `0700.HK` | `00700` (5 digits) |
| A-share | `600519.SH`, `000001.SZ` | `600519` (market `CN`) |
| SG | `D05.SG` | `D05` |

`all_symbol_names` has no lot size, tick, exchange or ETF flag and includes delisted codes: markets loaded that way
use lot 1, tick 0.01 (HK/SG 0.001), `Active=true` and the exchange MIC only for HK/CN/SG. Use `Symbols` for the
instruments you trade to get the contract details. Amounts are shares (`Precision.Amount` 1): the contract's `lotSize`
is `Stock.LotSize`, `Limits.Amount.Min` and, unless the exchange rules say otherwise, `Rules.MinBuyQty/BuyQtyStep`; order
quantities are sent as given (Tiger answers for odd lots). Indexes have no `ExgReal`; `Market.Calendar` is the market's MIC. `Market.Info["market"]` is the Tiger market code.

## Orders

- `Order.ID` is the global order id (a 64-bit number above 2^53: keep it as text). `clientOrderId` is stored as
  `user_mark` (returned as `ClientOrderID`, not searchable).
- CreateOrder returns only identifiers with status `open`; confirm with `FetchOrder`. `CodeExecutionUnknown` on an order
  write: query before resubmitting. Orders are never retried.
- Types: `market`, `limit`, `stop_market`, `stop_limit`, `trailing_stop_market` (`callbackRate` percent 0-100 or
  `trailingDistance` amount), `at_auction`, `at_auction_limit`. `take_profit_*`, `postOnly`, `reduceOnly` are refused.
  A stop trigger is `triggerPrice` (a `stop_market` may use `price`).
- `timeInForce` `DAY` (default), `GTC`, `GTD` (+ `goodTillDate` UTC ms; alone it implies GTD), `OPG`.
- Quantity in shares, fractional allowed; `params["cost"]` sends a cash amount. Lot and tick sizes are checked by Tiger;
  prices are rounded to the tick table only for markets loaded with contract details.
- `session` (US only): `""` regular, `ext` pre+regular+post, `night`, `all`. Other params (e.g. `adjust_limit`) are sent
  as order fields.
- `EditOrder` replaces quantity and price (`price` = limit price, or stop price of a plain stop; `triggerPrice` = stop
  price of a stop limit).
- `FetchOrders`: last 90 days when `since<=0`, `params["until"]` bounds the end.

## Balance

Global and paper accounts: one entry in the account currency, `Total` = net liquidation, `Free` = cash. Comprehensive
(`STANDARD`) accounts: one entry per currency, `Total` = cash balance, `Free` = cash available for trade.

## FetchOHLCV

Timeframes `1m 3m 5m 10m 15m 30m 45m 60m 1h 2h 3h 4h 6h 1d 1w 1M 1y`. Bars are raw unless `params["adjust"]` =
`AdjPre`; `AdjPost` is not supported. Without `since` the newest `limit` bars (default 251, 1200 per request max);
`params["until"]` (ms) bounds the end. `params["session"]` = `pre`, `regular`, `post`, `night` (also for the order
book). History requests count against the account's kline quota. Daily bars are stamped 00:00 of the exchange date.

## Market data permission

Quotes need the market data permission of the account, and a device holds it exclusively: `GrabQuote: true` claims it once on
the first quote request (what the Python SDK does by default), which takes it away from any other device using
the same tiger id. Off by default. A missing permission is `CodeForbidden`.

## Rate limits

Per tiger id and method, rolling 60 s: orders/quotes 120, accounts/assets/positions/kline/depth/contracts/calendar/
corporate_action 60, `all_symbol_names`/`grab_quote_permission` 10; `place_order` + `modify_order` share 5/s per
account. The adapter spaces requests per method; HTTP 429 / code 5 is `CodeRateLimit`.

## Verification

Offline tests only for account features: no account was available, and `testdata/` samples are built from the official
SDK field names, not real responses. `BANEXG_LIVE=1 go test -run Live ./exchanges/tiger` reaches the real gateway
without an account; the rest need `TIGER_ID` + `TIGER_PRIVATE_KEY` (optional `TIGER_ACCOUNT`, `TIGER_SITE`,
`TIGER_SYMBOL`) and are read-only.

## Calendar and contract metadata

- `FetchCalendar(market, ...)`: `market` is a symbol, `US`/`HK`/`CN`/`SG` or a MIC of those markets, empty = US; anything
  else is `CodeUnsupportMarket`. Bounds are inclusive dates of the market's zone. Tiger only reports the day type, so
  every day carries the regular session of the market; `EARLY_CLOSE` days are `HalfDay` with the full sessions (the
  closing time is not in the source). Only days the source reports as trading days are listed; the range it
  serves is not documented, so there is no `FetchCalendarSpan`.
- From `contracts` (when the response carries them): `Rules.ShortSell` (`shortable`), `MarginSpec` long/short
  initial and maintenance rates with `Source=account` (`MarginRate` = long initial), `Stock.Board` for A-shares.

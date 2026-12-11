# webull

Webull OpenAPI (HTTP only): US stocks/ETFs, plus HK stocks and Stock Connect A-shares on the HK site.
Docs: https://developer.webull.com/apis/docs (US), https://developer.webull.hk/apis/docs (HK).

```go
exg, err := bex.New("webull", map[string]interface{}{
    banexg.OptApiKey: appKey, banexg.OptApiSecret: appSecret,
    // banexg.OptToken: twoFAToken, // 2FA access token
    // banexg.OptUID: accountID,    // default: first CASH/MARGIN account
    // banexg.OptSite: "hk",        // hk jp sg th au my uk eu (default US)
    // banexg.OptEnv: "test",       // sandbox, US and hk sites only
})
```

## Credentials and options

| Option | Meaning |
|---|---|
| `ApiKey` / `ApiSecret` | app key / secret from the Webull website |
| `Token` | 2FA access token, needed when the app has 2FA enabled: obtain it once with the official SDK (approved in the Webull app, stored in `conf/token.txt`, first line). Not refreshed by the adapter |
| `UID` | Webull `account_id` (not the number shown in the app); param `account_id` overrides per call |
| `Exchanges` | MICs whose markets are listed (US MICs, XHKG, XSHG/XSHE); default US, site hk: US + HK |
| `Assets` | `stock` (default) and/or `etf` |
| `Symbols` | list these symbols only |
| `Site` | regional deployment |

Sandbox: `Env: "test"` on the US and hk sites; other sites have no sandbox (an error).

## Features

Supported: markets, tickers, order book (US depth > 1 needs Nasdaq TotalView), OHLCV, balance, positions, create / edit /
cancel / query orders.
Not supported: real-time streams, trading calendar, corporate actions / adjustment factors, fill history,
options/futures/crypto/event contracts.

## Symbols

| Market | banexg symbol | Webull `symbol` (= `Market.ID`) | `market` / category |
|---|---|---|---|
| US | `AAPL.US` | `AAPL` | `US` / `US_STOCK` (ETFs: `US_ETF` for data) |
| HK | `0700.HK` | `00700` | `HK` / `HK_STOCK` |
| A-share (Connect) | `600519.SH`, `000001.SZ` | `600519` | `CN` / `CN_STOCK` |

`Market.ExgReal` is the MIC; `Stock.Board` is set for A-shares (STAR / ChiNext / main). Amounts are shares (`Precision.Amount` 1); the instrument `lot_size` (HK board lot) is `Stock.LotSize`, `Limits.Amount.Min` and, unless the exchange rules say otherwise, `Rules.MinBuyQty/BuyQtyStep`. Orders other than `odd_lot_limit` must be whole lots.
Price precision is 0.01 (US sub-$1: 0.0001 applied when ordering) and 0.001 for HK; HK price-band ticks are not modelled.

## Orders

- `Order.ID` is the `client_order_id` (max 32 chars, generated if `clientOrderId` is not given): every Webull order endpoint is keyed by it. The Webull `order_id` is in `Info`.
- CreateOrder only gets identifiers back: the result has status `open`; an order can still end `FAILED` after risk checks, so confirm with FetchOrder. Do not resubmit after a timeout, query first.
- Types: `market`, `limit`, `stop_market`, `stop_limit`, `trailing_stop_market`; HK: `enhanced_limit`, `at_auction`,
  `at_auction_limit`, `odd_lot_limit` (HK has no plain `limit`); `market_on_open` / `market_on_close` (institutional).
  `take_profit_*`, `postOnly`, `reduceOnly` are refused.
- `timeInForce`: `DAY` (default), `GTC`, `GTD` (+ `goodTillDate` UTC ms, date taken in the market time zone; alone it implies GTD).
- Params: `session` (US only: `""` core, `ext`, `night`, `all`; stop orders must be regular), `cost` (US cash-amount
  market order), `triggerPrice`, `callbackRate` (percent) or `trailingDistance` (amount), `account_id`. Other params are
  sent as order fields (e.g. HK `no_party_ids`).
- Quantities are validated, never truncated: HK lots, fractional US quantity only for fractionable stocks with market orders of at most one share.
- `EditOrder` changes quantity, price and `triggerPrice`; `price` is the limit price, or the stop price of a plain stop.
- FetchOrders queries by UTC date, default window 30 days (the maximum window is not documented).

## FetchOHLCV

Timeframes `1m 5m 15m 30m 60m 1h 120m 2h 240m 4h 1d 1w 1M 1y`. Webull gives unadjusted minute bars but only
forward-adjusted daily and larger bars: without `params["adjust"]` a daily request returns the forward-adjusted series.
Explicit `adjust`: none only for minute bars, `pre` only for daily+, `post` never. Limits: minute bars 180 days, daily
5 years. `params["session"]` (US only): `pre`, `regular` (default), `post`, `night`, `ext`, `all`. Daily bar time is the
trading date at 00:00 UTC (unverified).

## Rate limits (production)

Market data 300/60s, account list 10/30s, balance/positions/order queries 2/2s, instruments 60/60s, order writes 600/60s (HK docs: 1 req/s for HK/A-share orders). 429 maps to `CodeRateLimit`.

## Errors

403 for unsubscribed market data or denied account is `CodeForbidden`; 5xx on order writes is `CodeExecutionUnknown`.
A bad request body can show up as `INVALID_TOKEN`. OpenAPI market data needs its own subscription (app subscriptions do
not count).

## Verification

No key was available: only offline tests (official signature vector, stub server). `BANEXG_LIVE=1 WEBULL_APP_KEY=...
WEBULL_APP_SECRET=... go test ./exchanges/webull -run Live` runs read-only calls (`WEBULL_ENV=test` for the sandbox).

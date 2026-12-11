# tradovate

Tradovate: CME, CBOT, NYMEX and COMEX futures. Demo (`Env: "test"`) and live.

```go
exg, err := bex.New("tradovate", map[string]interface{}{
    banexg.OptApiKey:    "user name",
    banexg.OptPassword:  "password",
    banexg.OptApiSecret: "API key secret (sec)",    // optional
    "Cid":               "API key client id (cid)", // optional
    banexg.OptEnv:       "test",                    // demo; omit for live
})
```

## Credentials and options

User name and password of the Tradovate account; the API key pair (cid / sec) is created in the account's API access
settings.

| Option | Meaning |
| --- | --- |
| `ApiKey` / `Password` | user name / password |
| `ApiSecret` / `Cid` | API key secret / client id (`Cid` is also a per-account credential key) |
| `UID` | trading account name or id, required when the user owns several open accounts |
| `Products` | limit the catalog, e.g. `[]string{"ES","NQ"}` |
| `AppId`, `AppVersion`, `DeviceId` | application name (default `banexg`), version, stable device id |

## Conventions
- `ExgReal` is the MIC (`XCME`, `XCBT`, `XNYM`, `XCEC`), `ContractSize` the value of one price point, amounts are whole
  contracts.
- Symbol: product + contract month `YYMM`, e.g. `ES2612`; the raw contract name (`ESZ6`) is `Market.ID`.
  `MapMarket("ESZ6", year)` accepts both. `TimeZone` is the exchange zone (America/Chicago). `Sessions` is empty.
  `Market.Product` is the product code (`ES`). Margins and fees are not in the catalog and stay unknown.
- The contract library needs a login: `LoadMarkets` fails without credentials.

## Features

Supported: tickers, order book, OHLCV (`1m 3m 5m 15m 30m 1h 2h 4h 1d`), balance, account access, positions, orders and
fill history, create / edit / cancel, contract chain (main contract = the nearer of the two front contracts with the
larger open interest), order book / OHLCV / own trade / balance / position streams.
Not supported: leverage/margin settings, trade stream, options, spreads, settlements, trading calendar and sessions, fees.

## Orders

- Types: `market`, `limit`, `stop_market`, `stop_limit`. No take profit or trailing types; `reduceOnly` / `postOnly` are
  refused.
- `triggerPrice` is the stop (`stop_market` may use `price`; `stop_limit` requires it).
- `timeInForce` GTC, IOC, FOK, GTD, DAY; GTD needs `goodTillDate` (UTC ms).
- Params: `clientOrderId`, `comment` (old `text` is rejected), `isAutomated` (default `true`, CME rule 536-B),
  `customTag50` (operator id, only with a NinjaTrader allow-list).
- Orders are never retried; on `CodeExecutionUnknown` reconcile with `FetchOrders` by client order id.
- `EditOrder` changes quantity, price, `triggerPrice` and `comment`, not type or time in force.
- Balance: equity = net liquidation, plus initial margin and open P&L; no available-margin figure.

## Behaviour notes
- Logins: at most 2 concurrent sessions per user, token renewal is automatic, failed logins are limited (5/hour).
  Time penalties are waited out (up to 60 s); captcha penalties return `CodeRateLimit`.
- `FetchTicker` / `FetchOrderBook` fail with `CodeMarketUnavailable` if no quote arrives within 5 s (closed market or no
  market data entitlement). Streams reconnect and restore subscriptions.
- `FetchOHLCV` with `since` loads `[since, until]`, otherwise the newest `limit` bars; the last bar may be forming.
- Order books are full DOM snapshots, a new object per update.

## Not verified against a real account
Everything behind a login was tested only against a local fake server. Verified live (no credentials): both socket
handshakes (`o` frame, `401` for an invalid `authorize`) and the bad-credential login mapping (`CodeUnauthorized`).
Open questions: meaning of `productSession` times, whether `cid` is also accepted as text, whether a bar `timestamp` is
the bar open time (assumed, as in the official chart example), bars in `Seconds` units, unrealized pnl, the error text
of every `failureReason`. Run `BANEXG_LIVE=1 go test ./exchanges/tradovate -run Live -v`; `TestLive_Account` needs
`TRADOVATE_USER`, `TRADOVATE_PASSWORD`, `TRADOVATE_CID`, `TRADOVATE_SECRET` of a demo account (read only).

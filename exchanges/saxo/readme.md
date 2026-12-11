# saxo

Saxo Bank OpenAPI: global stocks and forex spot, REST plus streaming. Environments: LIVE (default) and SIM (`Env: "test"`).

Supported: tickers, OHLCV, order book, balance, positions, create / edit / cancel / query orders, trading calendar, order
book / own trade / balance streams.
Not supported: bonds, futures, options, stock/futures CFDs (only `FxSpot` and `Stock` are loaded; ETFs traded as such are
not loaded as a separate class; metals such as `XAU/USD` are reported as `cfd`), candle/trade/position streams, fill
history, leverage and margin calls, related (OCO / bracket) orders.

## Credentials and tokens

Saxo has no API keys for data or trading: you supply an OAuth2 access token (the 24 hour developer token of the portal,
SIM only, or a token of your own app).

| Option | Meaning |
| --- | --- |
| `Token` | access token |
| `RefreshToken` | optional (also a per-account credential key) |
| `ApiKey` / `ApiSecret` | app key / app secret, needed to refresh |
| `RedirectUri` | sent with refreshes when your app requires it |
| `OnToken` | `banexg.FuncOnToken`, called after each refresh: persist the new refresh token, it rotates |
| `UID` | account key to trade on, default the default account of the client (param `accountKey` per call) |
| `Assets` | `forex` and/or `stock` (default both) |
| `Exchanges` | load stocks of these exchanges only (MIC or Saxo ExchangeId) |
| `Fractional` | stock amounts may have decimals (account enabled for fractional trading) |

With a refresh token, app key and secret the token is refreshed a minute before expiry and once after a 401.
Without them a 401 is `CodeUnauthorized`.

## Symbols

Market ID is `<Uic>:<AssetType>` (e.g. `211:Stock`). All markets are `spot`.

| Instrument | Rule | Examples |
| --- | --- | --- |
| Stock | `CODE:mic` -> `CODE.SUFFIX`, the two letter market of the exchange (segment MICs fall back to the operating MIC; unknown: country code or the MIC). HK codes padded to 4 digits; if two venues give the same symbol the later one becomes `CODE.MIC`. Stock Connect gives `.CN` | `AAPL:xnas` -> `AAPL.US`, `700:xhkg` -> `0700.HK`, `TTE:xpar` -> `TTE.FR` |
| Forex | `EURUSD` -> `EUR/USD` | `EUR/USD`, `XAU/USD` |

Loading stocks of all exchanges takes many requests: use `Exchanges`. Stock amounts are whole shares unless
`Fractional` is set: Saxo reports 4 decimals for US stocks, but accounts not enabled are refused. `Stock.LotSize` is Saxo's lot;
`LotSizeType` gives `Rules.OddLot`: `OddLotsNotAllowed` is `none` (the lot is then also the amount step), `BuyOnly`
(Stock Connect) is `sell`: buys need whole lots (`Limits.Amount.Min`, `Rules.MinBuyQty/BuyQtyStep`), odd lots can be sold.

Prices are rounded to the instrument's tick scheme.

## Market data

- Tickers: instruments without a market data subscription are left out of `FetchTickers`; `FetchTicker`,
  `FetchOrderBook` and `FetchOHLCV` of them return `CodeForbidden`. Prices may be delayed; forex `Last` is the mid price.
- `FetchOHLCV`: `1m 2m 3m 5m 10m 15m 30m 1h 2h 3h 4h 5h 6h 8h 1d 1w 1M`; `params["until"]` bounds the end. Forex
  `params["priceType"]` = `mid` (default), `bid`, `ask`; forex volume is 0. `params["session"]` = `ext` or `all` adds
  pre/post market samples.
- `FetchOrderBook`: quote plus `MarketDepth` when the account has it, else best bid/ask.
- `FetchCalendar(symbol or MIC, start, end)`: regular, pre, post, opening auction and overnight (`night`, listed under the
  date it ends on) sessions (needs the "Restricted: Read" permission). Saxo serves the schedule of the next few days only:
  other dates are not returned, `FetchCalendarSpan` gives the covered dates (the first and last can be partial). Dates are
  in the listing exchange's zone; forex has no exchange (`ExgReal` empty = OTC) and uses UTC dates, its sessions cut at 00:00 UTC.

## Account and orders

- Balance: `Total` = cash balance, `Free` = cash available for trading, in the account currency; also equity and margin.
- Positions: net positions of loaded markets.
- Types: `market`, `limit`, `stop_market` (`Stop` for forex, `StopIfTraded` for stocks; trigger `triggerPrice` or price),
  `stop_limit` (trigger `triggerPrice`/`stopLossPrice`, limit = `price`), `trailing_stop_market` (`triggerPrice`,
  `trailingDistance`, `trailingStep`). `take_profit_*`, `takeProfitPrice`, `callbackRate`, `reduceOnly`, `postOnly` are
  refused.
- Params: `timeInForce` DAY, GTC, IOC, FOK, GTD (+ `goodTillDate` ms); default DAY for market orders and stocks, GTC for
  forex. `clientOrderId` (max 50), `manualOrder` (default false = automated), `session` (`ext`/`all`; `night` rejected),
  `accountKey`, `requestId` (`x-request-id`: the same id within 15 s is `CodeDuplicateRequest`).
- A new order is reported `open`, even a market order: read the result with `FetchOrder` or `WatchMyTrades`. HTTP 202
  `TradeNotCompleted` is `CodeExecutionUnknown`: look the order up before retrying. Orders are never retried.
- `EditOrder` changes amount / price (`triggerPrice` for stops) of a working order.
- `FetchOrder` = open orders, else the last audit activity. `FetchOrders` needs a symbol; `Average` of finished orders can
  be 0.
- Streams: `WatchOrderBooks` (param `refreshRate`, ms), `WatchMyTrades`, `WatchBalance` (every 10 s). Order events
  missed during a reconnect are not replayed: reconcile with `FetchOrder(s)`.

## Tests

Live tests run against SIM only and need `BANEXG_LIVE=1` and `SAXO_TOKEN`; order placing tests also need
`BANEXG_LIVE_TRADE=1` and cancel all orders and close all positions of the account at the end.

```
BANEXG_LIVE=1 BANEXG_LIVE_TRADE=1 SAXO_TOKEN=... go test -count=1 -v -run TestLive_ ./exchanges/saxo/
```

### Verification status (SIM, 2026-12-08, 24 hour token, account without market data subscriptions)

Verified against the service: user/client/account keys; FxSpot catalog (186 instruments, `XAU/USD` etc. as `cfd`, tick 1e-5 for EURUSD), stock catalog (about 17,500 instruments on 45 exchanges; none of HKEX, LSE-main, SGX, Tokyo in SIM), tick schemes and rounding per band, trading schedule; forex quote, depth (2 levels with sizes), all 17 chart horizons and paging; stream: price subscription (snapshot + deltas), ENS fills, balance, `PUT authorize`, reconnect with new context and resubscribe; forex limit order -> query -> edit -> cancel, cancel of an unknown order, market fill -> position -> `FetchOrders` with average price -> flatten, `Stop`, `StopLimit`, `TrailingStop`; stock market order queued outside the session and cancelled, filled in the session (average price, position, closed again); balance with `CashAvailableForTrading`; error mapping of too small amount (`OrderValueToSmall` [sic]), margin, tick, duplicate request id, 403, 429.

Not verified (SIM account has no market data): stock quotes, stock chart, depth of stocks, `QuoteBook` of NBBO; partial fills; token refresh (needs an app key and secret); `TradeNotCompleted` (HTTP 202); reconnect after an abrupt network loss (only a forced reconnect). The catalog and fractional trading are per account; only one account existed.

Rate limits seen: reference data 60/min, chart 120/min, portfolio 240/min, balances and audit 60/min, infoprices 240/min
(list 30/min), orders 1/s (cancel 3/s), 10M requests/day per app.

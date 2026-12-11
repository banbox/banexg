# alpaca

Alpaca (US stocks and ETFs): account, positions, orders, bars, quotes, trading calendar, corporate actions, market
data and trade update websockets. Not supported: options, crypto, fundamentals, fill history (`FetchMyTrades`),
cancel-all / close-position, leverage, funding, balance and position streams.

```go
exg, err := bex.New("alpaca", map[string]interface{}{
    banexg.OptApiKey: "<key id>", banexg.OptApiSecret: "<secret key>",
    // banexg.OptEnv: "test",   // paper trading (paper keys!), market data is the same
    // banexg.OptFeed: "sip",   // default data feed: iex (free), sip (paid), delayed_sip, boats, overnight, otc
})
```

## Credentials and hosts

- Keys come from the Alpaca dashboard. `ApiKey` = key id (`APCA-API-KEY-ID`), `ApiSecret` = secret key (`APCA-API-SECRET-KEY`). **Every endpoint, market
  data included, needs them.** Live and paper accounts have different keys.
- Hosts: trading `api.alpaca.markets` (`OptEnv=test`: `paper-api.alpaca.markets`), data `data.alpaca.markets`,
  streams `wss://stream.data.alpaca.markets/v2/{feed}` and `wss://api.alpaca.markets/stream` (paper: `paper-api`).
  Override with `banexg.OptHosts` (keys `trade`, `data`, `ws_data`, `ws_trade`).
- Rate limit 200 requests/minute (free plan and Trading API); the adapter spaces calls 300 ms (`banexg.OptMinIntervalMs` changes it).
- Feed: param `feed` (`banexg.ParamFeed`, per call) > option `Feed` > account default for REST (`sip` with a subscription, else `iex`) / `iex` for
  websockets (`iex`, `sip`, `delayed_sip`, `test`). Free keys cannot query the latest 15 minutes of SIP data.

## Symbols and markets

`AAPL.US` -> id `AAPL`; class shares keep Alpaca's dot: `BRK.B.US` -> `BRK.B`. Markets are `spot`,
`Asset=stock` (Alpaca's asset list has no ETF flag, verified against real data, so ETFs are `stock` too; shortable, marginable, easy_to_borrow and attributes stay in `Info`), `Base=code`, `Quote=Settle=USD`,
`ExgReal` = MIC (NASDAQ XNAS, NYSE XNYS, AMEX XASE, ARCA/NYSEARCA ARCX, BATS BATS, OTC OTCM, TXSE TXSE; others as Alpaca names them).
`Active = tradable` (about 14.4k active assets, 0.9k of them not tradable). Only active `us_equity` assets are loaded. `Precision.Amount` is 1 share, or 1e-9 for fractionable
assets (`Limits.Cost.Min` = $1); price tick 0.01 (orders use 4 decimals below $1). `Sessions` is the regular session 09:30-16:00 (`TimeZone` America/New_York); pre-market, after-hours and overnight come from `FetchCalendar`. Commission-free (`Taker=Maker=0`, vouched for by `FeeSpec.RatesKnown`; SEC/TAF fees on sells are not modelled). `Rules.ShortSell` is the asset's `shortable` flag (unknown when the record has none); `MarginSpec.MaintLong/MaintShort` are `margin_requirement_long/short` (maintenance rates; the initial rate is not in the asset record).

## Data and account

- Tickers and last prices need explicit symbols. `FetchOrderBook` is the top of book only (Alpaca has no stock depth).
- `FetchOHLCV` timeframes: `1m..59m`, `1h..23h`, `1d`, `1w`, `1M/2M/3M/4M/6M/12M`. Without `since` the latest `limit` bars
  (default 100); `params["until"]` (ms) bounds the end. Prices are raw by default. `params[banexg.ParamAdjust]`:
  - `AdjPre`: server side, splits + cash dividends + spin-offs; the latest price is unchanged.
  - `AdjPost`: computed locally from corporate actions (splits, stock and cash dividends only). The earliest returned bar
    is the reference, and an action needs a bar before its ex-date inside the range to take effect.
- `FetchCalendar`: market is a symbol of a loaded market or an ISO 10383 MIC (empty = XNYS; anything else is
  `CodeUnsupportMarket`, a MIC Alpaca has no calendar for fails at Alpaca); sessions `pre`, `regular`, `post` (and
  `night` where Alpaca returns it, under the date Alpaca lists it); `HalfDay` when the regular session is shorter
  than 6 h. Days are ascending, unique and inside `[date(start), date(end)]` of the market's zone; Alpaca serves past
  and future dates, so there is no `FetchCalendarSpan`.
- `FetchCorpActions`: forward/reverse splits, stock and cash dividends. Spin-offs, mergers and name changes are skipped.
- Balance is in USD: `Total` = equity, `Free` = cash; `Info` has `buying_power`. Position `Contracts` = shares.
- Streams: trades, quotes (1 level), 1m bars only, own trades. One connection per stream; the free plan allows 30 symbols.

## Orders

| banexg type | Alpaca |
| --- | --- |
| `market` / `limit` | `market` / `limit` (`price` = limit price) |
| `stop_market` | `stop` (`params["triggerPrice"]`, or `price`) |
| `stop_limit` | `stop_limit` (`triggerPrice` + `price`) |
| `trailing_stop_market` | `trailing_stop` (`callbackRate` = percent, or `trailingDistance` = dollars; exactly one) |

- `take_profit_*` types, `postOnly`, `reduceOnly` and `triggerPrice` on market/limit orders are refused.
- `timeInForce`: `DAY` (default), `GTC`, `IOC`, `FOK`, `OPG`, `CLS`. `GTD` is not available. `OPG`/`CLS` with market or
  limit give opening/closing auction orders.
- `params["session"]="ext"` makes a limit day/gtc order eligible for pre-market/after-hours.
- Fractional shares: pass a fractional `amount` for fractionable assets (market + day only on Alpaca's side).
  Dollar amount: `params["cost"]` (market only).
- `clientOrderId` up to 128 chars. Unknown params are sent as order fields, so `order_class`, `take_profit`, `stop_loss`
  (bracket/oto/oco) pass through. Prices are rounded to cents (4 decimals under $1).
- `EditOrder`: whole shares only, returns a new order id, notional orders cannot be replaced; takes `triggerPrice`,
  `timeInForce`, `clientOrderId`.
- `CancelOrder` returns `canceling`. `FetchOrder` accepts an id or `clientOrderId`; order lists accept `params["until"]`.
- Statuses: `new/accepted/pending_new/pending_replace/held/stopped...` -> `open`, `partially_filled` -> `part_filled`,
  `filled/calculated` -> `filled`, `pending_cancel` -> `canceling`, `canceled/replaced` -> `canceled`,
  `expired/done_for_day` -> `expired`, `rejected/suspended` -> `rejected`.
- A 5xx on a trading request is `CodeExecutionUnknown` (never retried): query before resubmitting.

## Known limits

- One data stream connection per credential (`406 connection limit exceeded`); a just dropped one may count for a few
  seconds before the reconnect succeeds.
- Paper `replaced` and `new` events are not reported by `WatchMyTrades`.
- Cancelling an already canceled order succeeds (HTTP 204).
- The XNYS calendar returned no overnight session when tested.
- The `boats`/`overnight` feeds are not available over websocket.

## Verification (2026-12-08, paper account, free IEX data)

Live tested (`BANEXG_LIVE=1`, `APCA_API_KEY_ID`, `APCA_API_SECRET_KEY`; always paper): assets, balance, positions,
tickers, bars of all timeframe units and paging, adjustment around the 2020 AAPL split, top of book, calendar with half
day, corporate actions, orders (limit/market/stop/stop limit/trailing stop, day/gtc/opg/cls/fok, extended hours,
fractional, notional, client id), replace, cancel, queries, errors, data stream on the `test` feed with reconnect, trade
update stream, a pre-market fill and close.
Not verified: paid feeds live (`sip`/`delayed_sip`/`boats`/`overnight`), `iex` pushes during regular hours,
GTC/OPG/CLS execution, bracket pass-through, short selling fills, the 30 symbol stream limit.

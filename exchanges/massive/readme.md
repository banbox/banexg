# massive

Massive (formerly Polygon.io) read-only data source for US stocks and ETFs: reference tickers, aggregate bars,
snapshots, top of book, corporate actions, market calendar, financials and the stocks websocket (order book, 1m bars,
trades). No trading or account methods. Options, forex, crypto, indices and futures are out of scope.

```go
exg, err := bex.New("massive", map[string]interface{}{
    banexg.OptApiKey: "<key>",
    // banexg.OptSymbols: []string{"AAPL.US", "SPY.US"}, // load only these markets (one request each)
    // banexg.OptAssets:  []string{"etf"},               // stock and/or etf (default both)
    // massive.OptTypes:  "CS,ETF",                      // reference ticker types, overrides Assets
    // banexg.OptFeed:    "delayed",                     // websocket cluster: realtime (default) | delayed
    // banexg.OptMinIntervalMs: 12000,                   // ms between REST calls, see "Plans and limits"
})
```
No sandbox (`Env: "test"` does not work).

## Brand and hosts

Polygon.io renamed itself Massive on 2025-10-30 (same company, plans, prices and keys). As checked on 2026-12-07 both
`api.massive.com` and `api.polygon.io` answer with the same keys (no shutdown date published), and the websocket
accepts `wss://delayed.massive.com/stocks`. The massive hosts are used; override with `banexg.OptHosts`
(keys `rest`, `ws_rt`, `ws_delayed`) to use the polygon ones.

| Key | Default |
| --- | --- |
| `rest` | `https://api.massive.com` |
| `ws_rt` | `wss://socket.massive.com` (real-time, path `/stocks`) |
| `ws_delayed` | `wss://delayed.massive.com` (15 minutes delayed, path `/stocks`) |

## Credentials

`ApiKey` only (dashboard key), sent in the `Authorization` header. Every endpoint needs it; a bad websocket key gets
`auth_failed` and the server closes the connection.

## Plans and limits (docs checked 2026-12-07)

REST limit: free Basic **5 requests/minute**, every paid plan unlimited (counted per asset class). Calls are
spaced 50 ms; with a Basic key set `MinIntervalMs` to `12000` and expect loading all tickers (about 12 pages) to take
minutes (use `Symbols`).

| Data | Basic | Starter | Developer | Advanced |
| --- | --- | --- | --- | --- |
| bars, tickers, splits, dividends, holidays | yes, end-of-day, 2 y history | 15 min delayed, 5 y | 15 min delayed, 10 y | real-time, all history |
| snapshots (`FetchTicker(s)`) | no | 15 min delayed | 15 min delayed | real-time |
| last NBBO quote (`FetchOrderBook`) | no | no | no | real-time |
| ws minute bars (`AM`) | no | delayed | delayed | real-time |
| ws trades (`T`) | no | no | delayed | real-time |
| ws quotes (`Q`) | no | no | no | real-time |
| financials, ratios | no | no | no | yes (or the Financials & Ratios expansion) |

Business plans follow Advanced (quotes and trades streams / last quote need the Business + Expansion plan). A call the plan
does not include returns HTTP 403 `NOT_AUTHORIZED`, mapped to `errs.CodeForbidden`; 429 to `CodeRateLimit`; 401 to `CodeAccKeyError`.
Websocket: one connection per asset class and key, so a delayed and a real-time client cannot run
together; extra connections need Massive support.

## Symbols and markets

`AAPL.US` -> id `AAPL` (case-sensitive ticker); class shares keep the dot: `BRK.B.US` -> `BRK.B`. Markets are `spot` in
USD, `ExgReal` = primary exchange MIC, price tick 0.01, amount step 1 share. Asset is `etf` for ticker types
`ETF/ETN/ETS/ETV`, otherwise `stock`. Default types are `CS,ADRC,ETF,ETN,ETS`; OTC, warrants, rights, preferred and units
are not loaded. `Symbols` or `params["symbols"]` fetches only those tickers. Data methods and streams do not need
`LoadMarkets`. No ISIN. US sessions (New York): overnight 21:00-04:00 (from trade date 2026-12-07), pre 04:00-09:30,
regular 09:30-16:00, post 16:00-20:00.

## Methods

- Tickers and last prices: snapshots (250 symbols per request; with no symbols the whole market). `Last` = last trade, else day close, else minute
  bar; bid/ask from the last quote when the plan has quotes; sizes in shares. The snapshot is cleared at 9 PM ET each day.
- `FetchOrderBook`: one level (NBBO); Massive has no stock depth.
- `FetchOHLCV`: timeframes `Nm`, `Nh`, `Nd`, `Nw`, `NM`, `Ny` (any multiplier). `since<=0` returns the newest `limit`
  bars (default 100), `params["until"]` (ms) bounds the end. Intraday bars include extended and overnight trades; an empty
  minute has no bar. `Quote` = volume x vwap.
  - **Day stamps**: from 2026-12-07 Massive stamps a daily bar 9 PM ET of the evening before its trade date (24/5 week from
    Sunday 9 PM ET). The adapter normalizes day/week/month bars to 00:00 ET of the trade date for all history.
  - **Adjustment**: bars are raw by default. `params["adjust"]` `AdjPre` / `AdjPost` are computed locally from splits and
    cash dividends, relative to the returned range (`AdjPre` keeps the last bar, `AdjPost` the first); an action needs a
    bar before its ex-date in the range. Volumes stay raw. There is no `FetchAdjFactors`.
- `FetchCorpActions`: forward and reverse splits, stock dividends and cash dividends, by ex-date.
- `FetchCalendar(market, start, end)`: `market` is a symbol of a loaded market or a MIC (`XNAS` NASDAQ list, `OTCM` OTC list,
  `XNYS`/`ARCX`/`XASE`/`BATS` and empty the NYSE list; anything else is `CodeUnsupportMarket`). Weekdays minus the published
  closed holidays, with sessions in ET: `night` 9 PM-4 AM (trade dates from 2026-12-07, listed under the date it settles
  in; left out when the evening before is a closed holiday, since Massive does not say whether it opens), `pre` 4:00-9:30,
  `regular` 9:30-16:00, `post` 16:00-20:00.
  An `early-close` shortens `regular` to the published times, ends `post` at 17:00 (exchange rule, not in Massive docs) and sets `HalfDay`.
  **Massive lists only upcoming holidays**: the calendar is known from today (New York date) to the last holiday listed for
  the exchange. `FetchCalendarSpan` returns that span and `FetchCalendar` returns only days inside it - nothing before
  today, nothing beyond the last listed holiday, and nothing at all when no upcoming holiday is listed. `start<=0` means
  today, `end<=0` 90 days later.
- `FetchFinReports`: income, balance, cashflow (`annual`/`quarter`/`ttm`; no `ttm` for balance sheets) and valuation
  (latest snapshot only). `PubTime` is the filing date of the latest filing that included the period; currency is assumed
  USD. Plan-gated (see above). `Items` uses the standard `banexg.Fin*` names where Massive's name differs, and Massive's
  own name for everything else (values are USD units and decimals as published, nothing is scaled):

  | Statement | Massive field -> standard name |
  |---|---|
  | income | `net_income_loss_attributable_common_shareholders` -> `net_income`, `consolidated_net_income_loss` -> `net_income_total`, `basic_earnings_per_share` -> `eps_basic`, `diluted_earnings_per_share` -> `eps_diluted`, `income_before_income_taxes` -> `pretax_income`, `income_taxes` -> `income_tax`, `research_development` -> `rd_expense`, `selling_general_administrative` -> `sga_expense` |
  | balance | `total_current_assets` -> `current_assets`, `total_current_liabilities` -> `current_liabilities`, `cash_and_equivalents` -> `cash`, `inventories` -> `inventory`, `total_equity_attributable_to_parent` -> `total_equity` (and then `total_equity` -> `total_equity_total`) |
  | cashflow | `net_cash_from_operating_activities` -> `cash_from_operations`, `net_cash_from_investing_activities` -> `cash_from_investing`, `net_cash_from_financing_activities` -> `cash_from_financing`, `change_in_cash_and_equivalents` -> `net_change_in_cash` |
  | valuation | `price_to_earnings` -> `pe_ttm`, `price_to_book` -> `pb`, `price_to_sales` -> `ps_ttm`, `ev_to_ebitda` -> `ev_ebitda`, `return_on_equity` -> `roe`, `return_on_assets` -> `roa`, `cash` -> `cash_ratio` (it is the cash ratio, not a balance) |

  Names Massive already spells like the standard (`revenue`, `gross_profit`, `operating_income`, `ebitda`, `total_assets`,
  `total_liabilities`, `market_cap`, `enterprise_value`, `dividend_yield`, `free_cash_flow`) are unchanged. Capital
  expenditure, dividends and interest are not mapped (sign not verified). Only `revenue`,
  `net_income_loss_attributable_common_shareholders`, `basic_earnings_per_share` and the ratios are covered by recorded
  responses; the other names follow the Massive documentation.
- Streams (cluster per `Feed` / `params["feed"]`): `WatchTrades`, `WatchOrderBooks` (one level), `WatchOHLCVs` (`1m` only,
  final when sent). Reconnects re-authenticate and re-subscribe.

## Verification

No key was available: nothing was run against an authenticated endpoint. Live without a key: the 401 error body, the
legacy `api.polygon.io` host and the websocket handshake with `auth_failed`. Parsing is tested on doc samples; live tests
(`BANEXG_LIVE=1 MASSIVE_API_KEY=...`) skip without a key. A rejected websocket key makes the client keep retrying.

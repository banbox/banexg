# tushare

Read-only data source for China A-share markets: Tushare Pro API (https://tushare.pro/document/2). Registered name: `tushare`
(`bex.New("tushare", opts)`). Supported: markets, OHLCV, tickers (latest daily bar plus price limits, not real-time),
trading calendar, corporate actions, adjustment factors, fundamentals. Not supported: order book, trading, account,
websocket, real-time quotes. No sandbox (`Env: "test"` does not work). The API is plain HTTP, so the token travels
unencrypted.

Errors: rate limit messages are `CodeRateLimit` (retried), token errors `CodeAccKeyError`, missing points/permission
`CodeForbidden`.

## Credentials

`ApiKey` is the Tushare token (register at tushare.pro; permissions depend on your points). Without it every call, including
`LoadMarkets`, fails with `errs.CodeCredsRequired` before a request is sent.

## Points and rate limits (official table, doc 290)

120 points: only un-adjusted daily bars, 50 calls/min, 8000 calls/day. 2000 points: 200 calls/min, 100000 calls/day per API, access to every
interface below except `fund_daily`. 5000+ points: 500 calls/min. `stk_mins` is a separate permission ("A股历史分钟") independent of points.
Requests are spaced by 300 ms (200/min); `stock_basic` allows 50/min, which is enough because markets load once.
`LoadMarkets` needs `stock_basic` (2000 points), so a 120-point account cannot use the adapter.

| Method | Interface | Needs |
| --- | --- | --- |
| `LoadMarkets` | `stock_basic` (L, D, P), `fund_basic` (E; L, D), `index_basic` (SSE, SZSE, CSI) | 2000 |
| `FetchOHLCV` stock 1d / 1w / 1M | `daily` / `weekly` / `monthly` | 120 / 2000 / 2000 |
| `FetchOHLCV` stock 1m 5m 15m 30m 1h | `stk_mins` | separate permission |
| `FetchOHLCV` ETF 1d | `fund_daily` | 5000 |
| `FetchOHLCV` index 1d | `index_daily` | 2000 |
| `ParamAdjust`, `FetchAdjFactors` | `adj_factor` (stock), `fund_adj` (ETF) | 2000 |
| `FetchCorpActions` | `dividend` | 2000 |
| `FetchCalendar` | `trade_cal` | 2000 |
| `FetchFinReports` income / balance / cashflow | `income` / `balancesheet` / `cashflow` | 2000 |
| `FetchFinReports` valuation | `daily_basic` | 2000 |

## Markets and symbols

`Symbol` = `ID` = Tushare `ts_code`: `600519.SH`, `000001.SZ`, `430047.BJ` (BSE codes have moved to 920xxx.BJ, use what `stock_basic` returns).
`Base` is the code part, `Quote`=`Settle`=`CNY`, `Type=spot`, `Spot=true`. `ExgReal`: `.SH` XSHG, `.SZ` XSHE, `.BJ` BJSE; index vendors
with other suffixes (`.CSI`, `.SI`) have an empty `ExgReal`. `Sessions` = 09:30-11:30 and 13:00-15:00 (minutes from local midnight,
Beijing time). `Created` = list date; `Active` is false for delisted (D) and suspended-listing (P) securities, which stay in `Markets`
so history can be fetched. `Info` has the raw row (name, area, industry, board `market`, `is_hs`...).

- `AssetStock` (`stock_basic`): lots. Main board, ChiNext and CDR: `Precision.Amount`=100 (lot), `Limits.Amount.Min`=100. STAR Market (`market` = 科创板, 688xxx):
  at least 200 shares, then 1 share steps: `Limits.Amount.Min`=200, `Precision.Amount`=1. BSE (北交所): at least 100 shares, 1 share steps: `Min`=100, `Precision.Amount`=1.
  Price tick 0.01 (`PrecModeTickSize`).
- `Market.Stock.LotSize` of stocks and ETFs is the rule value above (100; STAR 200 minimum), not a field of the interface. `Ticker.Status` is not filled: the end-of-day ticker path (`daily` and `stk_limit`) carries no suspension data and no extra request is made; the catalog's suspension flag is `Market.Status`.
- `AssetETF` (`fund_basic` market E): every exchange-traded fund, so LOFs are included. Lot 100, tick 0.001.
- `AssetIndex` (`index_basic` SSE, SZSE, CSI): not tradable, zero precision. SW (Shenwan) indexes are not loaded: they need other interfaces for bars.
- Option `Assets` (`[]string` of `stock`, `etf`, `index`) restricts what is loaded; default is all three. On a symbol collision the stock wins.
- Not exposed as flags (the data is in `Info["name"]` / needs other interfaces): ST status (name prefix `ST`, `*ST`), price limits (10%, 20% ChiNext/STAR, 30% BSE, 5% ST), suspension (`suspend_d`), rights issues.

## FetchOHLCV

- Units: Tushare reports `vol` in lots (手) and `amount` in thousands of CNY; they are converted to shares (x100) and CNY (x1000). `stk_mins` already delivers shares and CNY.
  `daily` volume excludes after-hours fixed-price trading (`ah_vol`).
- Time: daily bars at 00:00 Beijing time of the trade date; weekly bars at the Monday of the week, monthly bars at the first day of the month (Tushare dates them by the last trade day);
  intraday bars at the open time (Tushare dates them by the close time, so 15:00 is the 14:59 bar). The 09:30 row of 1m data is the opening auction and is stamped 09:29.
- `since<=0` returns the latest `limit` bars (100 when `limit<=0`), paging backwards because Tushare answers newest first. With `since>0`, bars from `since` on, at most `limit`; `params["until"]` bounds the end.
- `params[banexg.ParamAdjust]` = `pre` or `post`: computed locally from `adj_factor` (`fund_adj` for ETFs), same as `tushare.pro_bar`: each bar gets the factor of its trade date,
  forward-adjusted prices are scaled by the last returned bar's factor (like `pro_bar`, whose reference is the last date of the request, so results change when new ex-dividend dates appear), backward-adjusted ones keep the earliest scale of the factor series.
  Weekly and monthly bars use the factor of their last trade day (also what `pro_bar` does). Indexes cannot be adjusted (`CodeNotSupport`).
- Timeframes outside the table above give `CodeInvalidTimeFrame` (no weekly or monthly bars for ETFs and indexes, no intraday for them either).

## Other methods

- `FetchAdjFactors`: Tushare's cumulative backward factors, one per trade date.
- `FetchCorpActions`: implemented plans only (rows with an `ex_date`). `CorpDividend` with `Cash`=`cash_div_tax` (pre-tax per share) and `CorpSplit` with `Ratio`=1+`stk_div`
  (bonus plus capitalization shares per old share); a row with both gives two actions on the same day. `PayTime`=`pay_date`. Rights issues (配股) are not available from this interface.
- `FetchCalendar(market, ...)`: market is a symbol or `XSHG`/`XSHE`/`BJSE` (or `SSE`/`SZSE`/`BSE`); all A-share exchanges share the SSE calendar except that SZSE is requested as `SZSE`.
  Each trading day has two `regular` sessions; auctions are not listed; no half days. Requested year by year.
- `FetchFinReports(symbol, statement, period, since, limit)`: `income`, `balance`, `cashflow`, `valuation`. Statements use `report_type=1` (consolidated; override with `params["report_type"]`),
  `period` `annual` (fiscal year-end reports) or `quarter`/empty (all reports, figures cumulative year to date as Tushare publishes them); `ttm` is `CodeNotSupport`.
  `PubTime` is the later of `ann_date` and `f_ann_date` plus one day (the Tushare dates carry no time of day, so the report counts as public from the end of that day);
  `valuation` (`daily_basic`) uses `EndTime` = trade date and `PubTime` = 17:00 that day. `Items` has every numeric column in source units
  (statements in CNY; `total_share`/`float_share`/`free_share` in 10k shares, `total_mv`/`circ_mv` in 10k CNY, ratios in percent). Only the per-stock interfaces are used (not the 5000-point `*_vip`).

## Known limits

- Terms: Tushare data is licensed for personal, non-commercial use according to the platform agreement.
- Page sizes are documented per interface (6000 for `daily`, 4500 for `monthly`, 8000 for `stk_mins`, 2000 for `dividend`/`fund_adj`); paging uses smaller thresholds.

## Verification

Unit tests use response samples from the official documentation; no token was available for a live run
(`BANEXG_LIVE=1 TUSHARE_TOKEN=... go test ./exchanges/tushare/ -run Live -v`).

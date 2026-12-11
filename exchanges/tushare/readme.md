# tushare

Read-only data source for China A-share markets: Tushare Pro API (https://tushare.pro/document/2). Registered name: `tushare`
(`bex.New("tushare", opts)`). Supported: markets, OHLCV, tickers (latest daily bar plus price limits, not real-time),
trading calendar, corporate actions, adjustment factors, fundamentals, groups (index constituents, SW2021 sector members,
risk warning periods). Not supported: order book, trading, account,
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
| `FetchPriceLimits`, limits of `FetchTicker` | `stk_limit` | 2000 |
| `FetchFinReports` income / balance / cashflow | `income` / `balancesheet` / `cashflow` | 2000 |
| `FetchFinReports` valuation | `daily_basic` | 2000 |
| `FetchGroups` sector, level of a sector | `index_classify` | 2000 (doc 181) |
| `FetchConstituents` `index:` | `index_weight` | 2000 (doc 96) |
| `FetchConstituents` `sector:` | `index_member_all` | 2000 (doc 335) |
| `FetchConstituents` `flag:risk_warning` | `namechange` | see Tushare doc 100 |

## Markets and symbols

`Symbol` = `ID` = Tushare `ts_code`: `600519.SH`, `000001.SZ`, `430047.BJ` (BSE codes have moved to 920xxx.BJ, use what `stock_basic` returns).
`Base` is the code part, `Quote`=`Settle` is `curr_type` of `stock_basic` (CNY; USD or HKD for B shares) and CNY for funds and indexes, `Type=spot`, `Spot=true`. `ExgReal`: `.SH` XSHG, `.SZ` XSHE, `.BJ` BJSE; index vendors
with other suffixes (`.CSI`, `.SI`) have an empty `ExgReal`. `Sessions` = 09:30-11:30 and 13:00-15:00 (minutes from local midnight,
Beijing time). `Created` = list date; `Active` is false for delisted (D) and suspended-listing (P) securities, which stay in `Markets`
so history can be fetched. `Info` has the raw row (name, area, industry, board `market`, `is_hs`...).

- `AssetStock` (`stock_basic`): amounts are shares, `Precision.Amount`=1 everywhere (an odd balance can be sold). Main board, ChiNext and CDR: lot 100 (`Stock.LotSize`, `Limits.Amount.Min`=100). STAR Market (`market` = 科创板, 688xxx):
  at least 200 shares, then 1 share steps: `Limits.Amount.Min`=200, `LotSize`=1. BSE (北交所): at least 100 shares, 1 share steps: `Min`=100, `LotSize`=1.
  Price tick 0.01 (`PrecModeTickSize`).
- `Market.Stock.LotSize` is the step of buy orders, a rule value and not a field of the interface: 100 for the main boards, ChiNext and funds, 1 share for STAR and BSE
  (their minimum order, 200 / 100 shares, is `Limits.Amount.Min` and `Rules.MinBuyQty`). `Market.Stock.Board` is `main` / `chinext` / `star` / `bse` (from the `market` column, CDR = `main`).
- `Market.Rules` holds the published exchange rules (`banexg.ExchangeRules`): stocks T+1, no short selling, price limit band by board, odd lots only when selling the whole remainder,
  stamp duty and transfer fee; funds: no stamp duty or transfer fee, price limit without a band. Not known from `fund_basic` and left unknown: whether a fund trades T+0
  (bond, gold, commodity, cross-border and money-market ETFs do; the listing does not tell ETFs from LOFs or QDII reliably) and its band (10% or 20%). `Info` keeps the raw `fund_type` / `invest_type` / `benchmark` columns; no recorded sample of their values exists here and cross-border funds are not marked, so nothing is derived from them.
  Indexes of vendors (`.CSI`) have no `ExgReal` and no `Calendar`: cross-border CSI indexes do not follow the A-share calendar and the listing does not mark them. `Ticker.Status` is not filled: the end-of-day ticker path (`daily` and `stk_limit`) carries no suspension data and no extra request is made; the catalog's suspension flag is `Market.Status`.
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
  Each trading day has two `regular` sessions; auctions are not listed; no half days. Requested year by year. Both bounds are Beijing dates and included;
  an unknown exchange or a symbol without an exchange calendar is an error; dates `trade_cal` has no rows for are not returned.
- `FetchPriceLimits(symbol, since, limit)`: daily limit-up/limit-down prices of a stock or fund (`stk_limit`), ascending; `Time` is 00:00 Beijing time of the trade date,
  `PrevClose` the reference price. Without `since` the latest `limit` days.
- `FetchFinReports(symbol, statement, period, since, limit)`: `income`, `balance`, `cashflow`, `valuation`. Statements use `report_type=1` (consolidated; override with `params["report_type"]`),
  `period` `annual` (fiscal year-end reports) or `quarter`/empty (all reports, figures cumulative year to date as Tushare publishes them); `ttm` (income and cashflow only) is derived locally with `banexg.TTMReports` from the cumulative figures; a balance sheet `ttm` is `CodeNotSupport`.
  `PubTime` is the later of `ann_date` and `f_ann_date` plus one day (the Tushare dates carry no time of day, so the report counts as public from the end of that day);
  `valuation` (`daily_basic`) uses `EndTime` = trade date and `PubTime` = 17:00 that day. `Items` has every numeric column: the columns of the table below under the standard `banexg.Fin*` names in standard units, every other column under its Tushare name in source units
  (statements in CNY; `free_share` in 10k shares, ratios such as `dv_ratio` in percent). Only the per-stock interfaces are used (not the 5000-point `*_vip`).

### Standard field names of `FetchFinReports`

| Statement | Tushare column → `Items` key (conversion) |
|---|---|
| income | `revenue`→`revenue`, `oper_cost`→`cost_of_revenue`, `rd_exp`→`rd_expense`, `operate_profit`→`operating_income`, `total_profit`→`pretax_income`, `income_tax`→`income_tax`, `n_income`→`net_income_total`, `n_income_attr_p`→`net_income`, `ebit`, `ebitda`, `basic_eps`→`eps_basic`, `diluted_eps`→`eps_diluted` |
| balance | `total_assets`, `total_cur_assets`→`current_assets`, `accounts_receiv`→`receivables`, `inventories`→`inventory`, `fix_assets`→`fixed_assets`, `goodwill`, `intan_assets`→`intangibles`, `total_liab`→`total_liabilities`, `total_cur_liab`→`current_liabilities`, `acct_payable`→`payables`, `st_borr`→`short_debt`, `lt_borr`→`long_debt`, `total_hldr_eqy_inc_min_int`→`total_equity_total`, `total_hldr_eqy_exc_min_int`→`total_equity`, `minority_int`→`minority_interest`, `undistr_porfit`→`retained_earnings` |
| cashflow | `n_cashflow_act`→`cash_from_operations`, `n_cashflow_inv_act`→`cash_from_investing`, `n_cash_flows_fnc_act`→`cash_from_financing`, `c_pay_acq_const_fiolta`→`capex` (×-1: an outflow), `n_incr_cash_cash_equ`→`net_change_in_cash` |
| valuation | `total_mv`→`market_cap` and `circ_mv`→`float_market_cap` (×10000, CNY), `total_share`→`shares_total` and `float_share`→`shares_float` (×10000, shares), `pe`, `pe_ttm`, `pb`, `ps`, `ps_ttm`, `dv_ttm`→`dividend_yield` (×0.01), `turnover_rate` (×0.01) |

`total_revenue` (营业总收入), `money_cap`, `free_cashflow`, `c_pay_dist_dpcp_int_exp` (dividends and interest together) and `dv_ratio` are not the standard figures and keep their names.

## Groups (`banexg.ConstituentFetcher`)

Group ids are `<kind>:<id>` (`banexg.GroupID`); symbols of members are `ts_code`, also for stocks that are not in `Markets`. All times are 00:00 Beijing time of a date;
`since` / `until` are taken as Beijing dates, both included, `<=0` = unbounded.

| Group | `FetchGroups(kind)` | `FetchConstituents` | Form |
| --- | --- | --- | --- |
| `index:<ts_code>` (`index:000300.SH`) | `index`: the loaded index markets (option `Assets` must include `index`), `Name` = index name | `index_weight` | snapshots |
| `sector:<src>:<index_code>` (`sector:SW2021:801010.SI`) | `sector`: `index_classify` of `params["scheme"]` (the Tushare `src`, default `SW2021`; `SW2014` is the older one), optionally only `params["level"]` = `L1`/`L2`/`L3` | `index_member_all`, `SW2021` only | intervals |
| `flag:risk_warning` | `flag`: this one group | `namechange` | intervals |

- **Index, snapshots** (`Constituents.Snapshot=true`): one `GroupSnapshot` per `trade_date` the index publisher released weights for (month ends for most indexes, so a range without such a date is empty),
  ascending, members sorted by symbol. `Weight` is decimal: Tushare's `weight` is a percentage and is divided by 100. A change between two snapshots happened at an unknown day in between.
  Any `index_code` of `index_weight` is accepted, loaded as a market or not; an index without data gives no snapshots.
- **Sector, intervals**: `Start` = `in_date`, `End` = `out_date` (0 = still a member; taken as the first day outside the sector, the documentation only calls it 剔除日期). A stock that left a sector and came back has several
  intervals. Both the current (`is_new=Y`, the default of the interface) and the past (`N`) memberships are requested. `GroupInfo.Level` is 1..3, `Parent` the group of the row whose `industry_code` is the `parent_code`.
  The sector code is the `index_code` (`801010.SI`), and its level, from `index_classify` (fetched once per scheme and kept for the life of the instance), picks `l1_code` / `l2_code` / `l3_code`.
  `index_member_all` has no other classification: another `src` is `CodeNotSupport`, although `FetchGroups` lists its sectors.
- **Risk warning, intervals**: derived from the name history, not from an official list of risk warnings. Every period a name starting with `ST`, `*ST`, `SST` or `S*ST` was in use is an interval from `start_date` to the day after
  `end_date` (the last day of the name); a name without `end_date` ends at the start of the next name of the stock, or is open (`End=0`). Touching or overlapping periods of one stock (`ST` followed by `*ST`, repeated rows) are one interval.
  The whole table is read on every call (no `ts_code` filter, about 2000 rows per request). Not covered: delisting-period names (`退`), which carry no ST prefix, and anything the name history does not show.
- Unknown groups, other flags (`flag:suspended`) and other kinds are `CodeNotSupport`; an unknown kind of `FetchGroups` is `CodeParamInvalid`.
- Paging. `index_weight`: its row limit is not documented, so a response of 2000 rows or more is treated as possibly cut: the oldest `trade_date` in it is dropped and requested again as the `end_date` of the next request
  (this assumes a cut response keeps the newest rows, as the other interfaces do). When such a response holds a single date the call fails with `CodeInvalidResponse` instead of returning a list that may be cut, so
  indexes with 2000 or more constituents cannot be read. `index_member_all` and `namechange` are read with the generic `limit=2000` / `offset` parameters until a response is shorter.

## Known limits

- Terms: Tushare data is licensed for personal, non-commercial use according to the platform agreement.
- Page sizes are documented per interface (6000 for `daily`, 4500 for `monthly`, 8000 for `stk_mins`, 2000 for `dividend`/`fund_adj`); paging uses smaller thresholds.

## Verification

Unit tests use response samples from the official documentation; no token was available for a live run
(`BANEXG_LIVE=1 TUSHARE_TOKEN=... go test ./exchanges/tushare/ -run Live -v`).

The samples of the group interfaces (`index_weight`, `index_classify`, `index_member_all`, `namechange`) are hand-written rows in the documented schema (docs 96, 181, 335, 100), not recorded responses, and nothing of
`FetchGroups` / `FetchConstituents` was run live. Unverified assumptions: `index_classify` without `level` returns every level; `index_member_all` needs `is_new=N` for past members and takes the `index_code` as `l*_code`;
`namechange` without `ts_code` returns all stocks and honours `limit` / `offset`; the order in which `index_weight` cuts a long response; the points in the table above.

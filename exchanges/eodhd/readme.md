# eodhd

EODHD (EOD Historical Data) read-only data source for global stocks and ETFs: OHLCV bars, delayed real-time quotes,
exchange catalogs, dividends and splits, adjustment factors, fundamentals and exchange trading hours / holidays.
Not supported: order book, trading, account, websocket, options, bonds, macro data.

```go
exg, err := bex.New("eodhd", map[string]interface{}{
    banexg.OptApiKey: "<token>",
    // banexg.OptExchanges: []string{"US", "HK"},  // EODHD exchange codes (not MICs) loaded by LoadMarkets, default US
    // eodhd.OptDelisted:   true,                  // also load delisted tickers (inactive)
    // banexg.OptMinIntervalMs: 60,                // ms between REST calls
})
```
No sandbox (`Env: "test"` does not work); use the `demo` token to try it.

## Credential

`ApiKey` is the API token from your EODHD account (sent in the `Authorization` header, not the URL). The public token `demo` serves AAPL.US, TSLA.US, VTI.US,
AMZN.US, BTC-USD.CC and EURUSD.FOREX (MSFT.US answered too on 2026-12-08), but not the catalog, exchange details
or other symbols (HTTP 403).

## Symbols and ids

Symbols follow the repo convention `CODE.SUFFIX` with a two letter market suffix; EODHD ids are `CODE.EXCHANGE`.
`Market.ID` is the EODHD id.

| EODHD | symbol suffix | MIC | | EODHD | symbol suffix | MIC |
| --- | --- | --- | --- | --- | --- | --- |
| US | US | per ticker (XNAS, XNYS, ARCX, XASE, BATS, OTCM) | | KO / KQ | KS / KQ | XKRX / XKOS |
| TO / V / NEO | CA / CV / NE | XTSE / XTSX / NEOE | | TW / TWO | TW / TWO | XTAI / ROCO |
| MX / SA / BA | MX / SA / AR | XMEX / BVMF / XBUE | | SG / KLSE / BK / JK | SG / MY / TH / ID | XSES / XKLS / XBKK / XIDX |
| LSE | GB | XLON | | NSE / BSE | NS / BO | XNSE / XBOM |
| XETRA / F | DE / FF | XETR / XFRA | | AU / NZ | AU / NZ | XASX / XNZE |
| PA AS BR LS MC MI | FR NL BR PT ES IT | XPAR XAMS XBRU XLIS XMAD XMIL | | HK | HK | XHKG |
| SW ST HE CO OL VI WAR | CH SE FI DK NO AT PL | XSWX XSTO XHEL XCSE XOSL XWBO XWAR | | SHG / SHE | SH / SZ | XSHG / XSHE |
| TA / JSE | IL / ZA | XTAE / XJSE | | TSE | JP | XTKS |

Examples: `AAPL.US`, `0700.HK`, `600519.SH` (EODHD `600519.SHG`), `000001.SZ` (`000001.SHE`), `7203.JP`
(`7203.TSE`), `VOD.GB` (`VOD.LSE`). Any suffix not in the table is an EODHD exchange code and passes through
unchanged, so `EURUSD.FOREX`, `BTC-USD.CC` and `GSPC.INDX` work for the data calls (without market info, UTC day
stamps). Exchanges missing from the table can be used by their EODHD code the same way. Caveat: the suffix `IL` means
Tel Aviv (EODHD `TA`), so the London `IL` exchange is not reachable.

Data calls need no catalog: the id and the exchange time zone come from the symbol. `LoadMarkets` (paid plans)
loads the exchanges in `Exchanges`: common and preferred stock become
`stock`, ETF `etf`, INDEX `index`; funds, warrants, units and notes are skipped. `Quote`/`Settle` is
the listing currency, amount step 1 share, no price tick. Sessions (pre-market, regular split at lunch, after-hours)
are skipped when the plan denies exchange details. Stocks and ETFs have an ISIN.

## Features

| Method | Cost (API calls) | Notes |
| --- | --- | --- |
| `FetchOHLCV` | 1 / 5 intraday | 1d 1w 1M and 1m 5m 15m 30m 1h |
| tickers, last prices | 1 per symbol | up to 50 symbols per request |
| `FetchCorpActions` | 2 | dividends and splits |
| `FetchAdjFactors` | 3 | |
| `FetchFinReports` | 10 | |
| `FetchCalendar` | 1 | |
| `LoadMarkets` | 2 per exchange | paid plans |

**OHLCV.** `since<=0` gives the latest `limit` bars (default 100), `params["until"]` bounds the end, ascending.
Day bars are stamped 00:00 local time of the exchange, week bars on the Monday and month bars on the 1st (EODHD dates
them by the first trading day); intraday bars at their start (UTC timestamps). Volume is in shares, `Quote` is 0.
Prices are raw (EODHD `close` is not adjusted; `adjusted_close` is). `params[banexg.ParamAdjust]` = `AdjPre`/`AdjPost`:
for 1d/1w/1M the ratio `adjusted_close/close` of each bar relative to the last (pre) or first (post) returned bar
(splits and dividends); intraday uses `FetchAdjFactors` rebased to the returned range. Weekly and monthly bars are
aggregated by EODHD from the days in `from..to`, so the request starts at the first day of the period; a bar cut
off by an explicit mid-period `until` is partial. 1m is limited to 120 days per request, 5m 600, 1h 7200 (the adapter
pages through windows); 15m and 30m are accepted by the API and the official Python library, but the docs list only
1m/5m/1h. US 1m data starts 2004, other intraday data 2020-10; US intraday includes pre-market and after-hours.

**Corporate actions.** Dividends: `Cash` is `unadjustedValue` (per share as paid at the ex-date; `value` is
adjusted for later splits), `PayTime` the payment date. Splits: `Ratio` = new/old shares (`4.0/1.0` is 4, a 1:10
reverse split 0.1; 1:1 entries are dropped). `FetchAdjFactors` returns the cumulative backward factor at each
ex-date from `adjusted_close/close` of the first daily bar on or after it, relative to the first bar of the history
(post-adjusted = raw * Factor). `adjusted_close` has 4 decimals, so very low priced early history carries that
rounding.

**Fundamentals.** `FinIncome/FinBalance/FinCashflow` with period `annual`, `quarter` or `ttm` (income and cashflow
only, summed locally from four single-quarter reports), newest `limit` periods when `since<=0`. `PubTime` is the filing
date (0 when missing), currency from the record. `FinValuation` is the current `Highlights` + `Valuation` snapshot
(`EndTime=PubTime=now`; no history). Funds and indexes return an empty list.

`Items` uses the standard `banexg.Fin*` names for the fields below and the source name lower-cased (`netreceivables`)
for every other numeric field. EODHD reports money in units of the record's currency and ratios as decimals, so no
value is scaled.

| Statement | EODHD field -> standard name |
|---|---|
| income | `totalRevenue` -> `revenue`, `costOfRevenue` -> `cost_of_revenue`, `grossProfit` -> `gross_profit`, `researchDevelopment` -> `rd_expense`, `sellingGeneralAdministrative` -> `sga_expense`, `operatingIncome` -> `operating_income`, `incomeBeforeTax` -> `pretax_income`, `incomeTaxExpense` -> `income_tax`, `netIncome` -> `net_income`, `ebit`, `ebitda` |
| balance | `totalAssets` -> `total_assets`, `totalCurrentAssets` -> `current_assets`, `cashAndEquivalents` -> `cash`, `inventory`, `goodWill` -> `goodwill`, `totalLiab` -> `total_liabilities`, `totalCurrentLiabilities` -> `current_liabilities`, `accountsPayable` -> `payables`, `shortTermDebt` -> `short_debt`, `longTermDebt` -> `long_debt`, `totalStockholderEquity` -> `total_equity`, `retainedEarnings` -> `retained_earnings` |
| cashflow | `totalCashFromOperatingActivities` -> `cash_from_operations`, `totalCashflowsFromInvestingActivities` -> `cash_from_investing`, `totalCashFromFinancingActivities` -> `cash_from_financing`, `freeCashFlow` -> `free_cash_flow`, `changeInCash` -> `net_change_in_cash` |
| valuation | `MarketCapitalization` -> `market_cap`, `TrailingPE` -> `pe_ttm`, `ForwardPE` -> `pe_forward`, `PriceSalesTTM` -> `ps_ttm`, `PriceBookMRQ` -> `pb`, `DividendYield` -> `dividend_yield`, `EnterpriseValue` -> `enterprise_value`, `EnterpriseValueEbitda` -> `ev_ebitda`, `ReturnOnEquityTTM` -> `roe`, `ReturnOnAssetsTTM` -> `roa`, `EBITDA` -> `ebitda` |

Not mapped because their sign or scope is not documented: `capitalExpenditures`, `dividendsPaid`, `interestExpense`,
`totalOperatingExpenses`; `Highlights.PERatio` stays `peratio` (the same figure as `TrailingPE`). Only `totalRevenue`,
`grossProfit`, `netIncome` and the valuation fields are covered by recorded responses; the other names follow the
EODHD documentation.

**Calendar.** `market` is a symbol, an EODHD exchange code, a suffix or a MIC (an unknown value is sent as an EODHD
exchange code and fails when EODHD has none). Sessions: pre-market, regular (split at lunch) and after-hours as
published; a session that runs past local midnight is cut there, each piece under its own date. `Official` = closed,
`EarlyClose` = regular session ends at the given time and the after-hours session is dropped, `Bank` = exchange open.
EODHD publishes holidays for a limited window: `FetchCalendarSpan` returns the dates from the first to the last holiday
it lists, and `FetchCalendar` returns only days inside that span (none when no holiday is listed) - dates outside it are
never answered as plain working days. `startMS<=0` / `endMS<=0` mean the start / end of the span.

## Errors and limits

401 invalid token -> `CodeAccKeyError`; 402 daily calls exhausted (reset 00:00 GMT) and 403 not in the plan ->
`CodeForbidden`; 404 -> `CodeDataNotFound`; 400/422 (`{"errors":{...}}`) -> `CodeParamInvalid`; 429 -> `CodeRateLimit`
(retried after `Retry-After`). Limits: 1000 requests per minute, 100,000 calls per day on paid plans (20 on the free
plan). Real-time quotes can contain `"NA"` numbers (read as 0).

## Known limits

- Real-time quotes are delayed (15 to 20 minutes for most exchanges) and carry no bid/ask, so `Last == Close`;
  `FetchTickers` needs explicit symbols. The `us-quote-delayed` endpoint has US bid/ask but no sizes and is not used.
- No order book, websocket, options, bonds or macro data.
- `v2/exchange-details` and the catalog are not available to the demo token; their parsing is tested against fixtures
  written from the documentation and not verified against live responses.
- EODHD HK codes are used as listed (`0700.HK`, four digits).

## Verification

Live with the public `demo` token (`BANEXG_LIVE=1 go test ./exchanges/eodhd/ -run Live -v`, or `EODHD_API_TOKEN`);
fixtures are real demo responses except exchange details and symbol lists, written from the docs. Paid-plan catalog and
calendar are not verified.

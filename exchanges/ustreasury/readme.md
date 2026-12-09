# ustreasury

Read-only data source for U.S. Treasury securities and rates. Registered name: `ustreasury`.
Supported: bond catalog and info, yield curves, FRED series as daily klines. Not supported: tickers, order book, trading,
account, websocket. No sandbox (`Env: "test"` does not work).

| Source | Host | Key | Used for |
| --- | --- | --- | --- |
| FiscalData `accounting/od/auctions_query` | api.fiscaldata.treasury.gov | none | `LoadMarkets`, `FetchBondInfo` |
| Daily Treasury Rates CSV feed | home.treasury.gov | none | `FetchYieldCurves` |
| FRED `series/observations` | api.stlouisfed.org | free API key | `FetchOHLCV` |

## Methods

- `LoadMarkets`: all Treasury securities that have not matured, one `Market` per CUSIP (bills, notes, bonds, TIPS, FRNs; reopenings share a CUSIP). `Asset=bond`, `Type=spot`, `Quote=Settle=USD`, `Expiry`=maturity, `Created`=original issue date. `Active` is false for securities announced/auctioned but not yet issued. `ExgReal` is empty (Treasuries trade OTC, no MIC). `Info` holds the auctions_query row (selected fields).
- `FetchBondInfo(symbol)`: symbol is a CUSIP or a 12-char US ISIN. Coupon is `int_rate/100` (0.05125); `CouponFreq` 0 for bills, 2 for notes/bonds, 4 for FRNs; `DayCount` ACT/360 for bills else ACT/ACT; `FaceValue` 100 (price quoted per 100, minimum bid is 100 USD). Floating rate notes have `Coupon=0` (the spread is in `Info["spread"]`). The ISIN is computed (`US`+CUSIP+Luhn check digit).
- `FetchYieldCurves(curve, since, limit)`: `curve` is `par` (default, daily par yield curve) or `real` (par real yield curve, TIPS; data from 2003). Tenor keys: `1M 1.5M 2M 3M 4M 6M 1Y 2Y 3Y 5Y 7Y 10Y 20Y 30Y` (the `real` curve has `5Y 7Y 10Y 20Y 30Y`). Values are decimals (0.045 = 4.5%). Tenors not published on a day (e.g. 1.5M before 2025) are absent from the map. Result is ascending by time (UTC midnight). `since > 0`: curves from that day on, at most `limit` when `limit > 0`. `since <= 0`: the latest `limit` curves (30 when `limit <= 0`). The feed is queried one year per request.
- `FetchOHLCV(seriesId, "1d", since, limit)`: a FRED series (e.g. `DGS10`, `SOFR`, `DFF`) as klines with O=H=L=C=value, volume 0, at the series' native frequency (any other timeframe is rejected). `since <= 0 && limit > 0` returns the latest `limit` observations. FRED's `"."` (missing) observations are dropped after the limit is applied, so fewer than `limit` rows can come back. Extra `params` (`units`, `frequency`, `aggregation_method`, `realtime_start`, ...) are passed through to FRED. FRED values are percents as published (`DGS10` 5.01 means 5.01%), not ratios.

## Credentials

`ApiKey` is the FRED API key (free, from fred.stlouisfed.org). Without it FRED calls fail with `errs.CodeCredsRequired` before any request is sent; the Treasury sources are unaffected. An invalid key returns `errs.CodeUnauthorized` (FRED answers HTTP 400 with an `api_key` message).

## Symbols

- Securities: CUSIP, e.g. `912810QX9` (also the market ID). ISIN is accepted by `FetchBondInfo` only.
- FRED series: the FRED series id; not part of `Markets`.

## Known limits

- FiscalData is updated on business days; the auctions dataset lists announced future auctions with empty results, so a new security can have `Coupon=0` until its auction results are published.
- The rates feed answers 404 for years with no data; this is treated as an empty year.
- FRED rate limit is 120 requests per minute (documented by FRED); requests are spaced by 200 ms.
- The `real` and `par` feeds are published once a day after the close; FRED copies them with a lag of about one day.
- Not covered: bills rates (discount/coupon equivalent) and long-term rate feeds of home.treasury.gov, other FiscalData datasets.

## Verification

Parsers are tested on real FiscalData and Treasury excerpts; the FRED sample follows the documentation (no key was
available, so FRED is unverified). `BANEXG_LIVE=1 go test ./exchanges/ustreasury/ -run Live -v` hits the public endpoints;
set `FRED_API_KEY` to include FRED.

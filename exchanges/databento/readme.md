# databento

Read-only adapter of the Databento **Historical** HTTP API (`https://hist.databento.com/v0`): futures bars, contract
definitions, settlement prices and open interest, mainly CME Globex (`GLBX.MDP3`). The Live API is a custom TCP
protocol and is not implemented. Requests ask for `encoding=json` (JSON Lines), so the DBN binary format is not needed.

```go
exg, err := bex.New("databento", map[string]interface{}{
    banexg.OptApiKey:   "db-...",             // from the Databento portal
    banexg.OptFeed:     "GLBX.MDP3",          // default dataset; params["feed"] overrides per call
    banexg.OptProducts: []string{"ES", "NQ"}, // products loaded by LoadMarkets (required there)
})
```
No sandbox (`Env: "test"` does not work).

## Features
Supported: markets (outright futures only), OHLCV (`1s 1m 1h 1d`), contract chain and main contract, settlements.
Not supported: tickers, order book, account, trading, streams (history only).
`FetchDatasetRange` (available range, free) and `EstimateCost` (USD, free) are methods of `*databento.Databento`:
call `EstimateCost` before large requests, every data request is billed.

## Symbols
| Input | Meaning | Request |
| --- | --- | --- |
| `ES.c.0`, `ES.v.0`, `CL.n.1` | continuous: `ROOT.RULE.RANK`, rule `c` calendar / `v` volume / `n` open interest (unadjusted; the instrument changes at each roll) | `stype_in=continuous` |
| `ESZ6`, `NGN25` | raw symbol (`Market.ID`) | `stype_in=raw_symbol` |
| `ES2612` | standard symbol: product + contract month `YYMM`, the same as the tradovate adapter | the catalog raw symbol when loaded, else the candidates `ESZ6,ESZ26` |

Raw GLBX symbols carry a one digit year (`ESZ6`), so a decade-old and a current contract share a name: a range that
spans ten years can mix them.

## Markets
Linear futures; `ExgReal` is the exchange MIC, `Product` and `Underlying` the product code as the definition spells it, amounts are whole contracts, tick size, contract size (value of one price
point), daily limits, expiry, delivery month and minimum lot come from the definitions; expired contracts are inactive.
`Market.Product` is the product code of the definition (`ES`); `Rules.PriceLimit` is yes when the definition carries a
limit price (`Limits.Price`). Delivery type, margins and fees are not in the definitions and stay unknown.
`LoadMarkets` reads the last 4 days of definitions for `Products` and skips spreads and options. Time zones are set for
common CME/Eurex/ICE exchanges only.

## Data conventions
- A bar with a missing price is dropped; a settlement without price keeps only its open interest.
- `FetchOHLCV`: bars stamped at the bar start (`ts_event`); no bar for a period without trades. `ohlcv-1d` is based
  on UTC dates and the electronic session only. Without `since` the latest `limit` bars (default 100) ending at
  `params["until"]` (inclusive) or the end of the available data are returned: the window starts at 1.5x the bars
  needed and triples while too few bars come back (each try is billed). Ranges are clipped to
  `metadata.get_dataset_range`, so a `since` after the data returns an empty list without a billed request.
- `FetchSettlements`: settlement price and open interest joined by session date (stamped 00:00 UTC). Several records may share a date, the last one wins; a delete action drops
  the value. Final/intraday flags are not interpreted. Open interest and cleared volume appear the
  next UTC day.
- `FetchMainContract`: the continuous front contract; `params["rule"]` `v` volume (default), `n` open interest, `c` calendar.

## Errors and limits
401 `AccKeyError`, 402/403 `Forbidden`, 404 `DataNotFound`, 422 `ParamInvalid` / `SymbolInvalid`, 429 `RateLimit`.
100 time series and 20 metadata requests per second, 100 concurrent connections.

## Not verified
Only the rejected-key response was seen live (no key available). Everything else was tested against stubs following the
documented encoding. Run `BANEXG_LIVE=1 DATABENTO_API_KEY=db-... go test ./exchanges/databento -run Live -v` to check
(it bills a few 1m bars). No HTTP timeout is set (large requests can run long).

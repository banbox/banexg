# ig

IG Group: forex and CFDs on indices, commodities, shares and crypto (CFD / spread bet accounts), REST plus streaming.
Registered name `ig`.

## Credentials and environments
- `ApiKey` = IG API key (create it in My IG settings), `Password` = login password, option `Username` = login identifier (required; also a per-account credential key).
- `Env: "test"` (or `"demo"`) selects `https://demo-api.ig.com/gateway/deal`; default is `https://api.ig.com/gateway/deal`.
- Options: `UID` (IG account id to trade, default the login's default account), `OAuth: true` (OAuth login instead of the
  default CST tokens), `EncryptPassword: true` (needed in some regions), `Epics`, `SearchTerms`, `NavNodes` (see Markets).
- An expired session triggers one new login and a repeat of the request.
  processing, so this is safe for orders too).

## Markets and symbols
IG has no "all instruments" endpoint, so `LoadMarkets` loads `Epics` + results of `SearchTerms` + the subtree of each
`NavNodes` id. With none set, the forex majors are searched (EUR/USD GBP/USD USD/JPY USD/CHF AUD/USD USD/CAD NZD/USD).
`Market.ID` = epic, `Type=spot`, `Margin=true`, `Asset` = `forex` (type CURRENCIES) or `cfd`, `Settle=Quote` = default currency.
A percentage `marginFactor` fills `MarginRate` and `MarginSpec.InitLong/InitShort` (source `venue`); other units are not converted.

| Epic | Symbol | Rule |
|---|---|---|
| `CS.D.EURUSD.CFD.IP` | `EUR/USD` | forex: `AAA/BBB` from the instrument name, else the 6 letter epic token |
| `CS.D.EURUSD.MINI.IP` | `EUR/USD#MINI` | epics sharing a symbol: undated < DFB < dated, standard < Mini, then epic; the others get `#<epic variant>` (`#DEC-26` for dated), still clashing: `.<epic>` |
| `IX.D.SPTRD.IFD.IP` | `US500/USD` | non-forex: epic token (aliased: SPTRD US500, DOW US30, NASDAQ US100, RUSSELL US2000, FTSE UK100, DAX DE40, CAC FR40, ASX AU200, NIKKEI JP225, HANGSENG HK50, CFDGOLD XAU, CFDSILVER XAG) + default currency |
| `CS.D.CFDGOLD.CFDGC.IP` | `XAU/USD` | |
| `UC.D.AAPL.CASH.IP` | `AAPL/USD` | share CFDs use the epic token |

Units: **amounts are IG contracts** (the `size` of IG requests), not base units; `Market.ContractSize` is informational and
lot details stay in `Market.Info`. Minimum amount = the minimum deal size. `EDITS_ONLY` markets are close-only. Snapshot
prices are already divided by IG's scaling factor. No sessions or calendar (opening hours are free text).

## Features
Supported: tickers (last = mid; closed markets have bid = ask = 0), order book (one level; the size shown is the minimum
deal size), OHLCV, balance, account access, positions, create / edit / cancel / query orders, order book and own trade
streams. `EditPosition(symbol, dealId, params)` on `*ig.IG` changes the stop / limit of an open deal.
Not supported: swap rates, calendar, fill and income history, balance / candle / trade streams, leverage setting.

## History
Timeframes `1s 1m 2m 3m 5m 10m 15m 30m 1h 2h 3h 4h 1d 1w 1M`; time is the candle start, volume the tick count.
`params["priceType"]` = `mid` (default), `bid`, `ask`, `last`. **Weekly allowance: 10,000 data points per account**; an
exhausted one is `CodeForbidden`. The last candle may be unfinished.

## Orders
IG is deal based: each request is confirmed before returning, and a rejected deal is returned as an error. A lost response
is recovered through the deal reference (`clientOrderId`, `[A-Za-z0-9_-]{1,30}`, generated if absent); if IG does not know
it, the error is `CodeExecutionUnknown`. Orders are never retried. `Order.ID` = `dealId`.

- Types: `market` (opens a deal; `timeInForce` IOC default or FOK), `limit` and `stop_market` (working orders; GTC, or GTD
  with `goodTillDate`). No `stop_limit`, take profit or trailing order types, no post-only.
- Attached to the entry: `stopLossPrice` / `takeProfitPrice` (levels), `stopLossDistance` / `takeProfitDistance` (price
  units), `guaranteedStop`; market orders only: `trailing: true` + `trailingStep` + `stopLossDistance`. The old keys
  `stopDistance`, `limitDistance`, `trailingStop`, `trailingStopIncrement` are rejected.
- Hedging: `forceOpen` (default false = net against an opposite deal; true when a stop/limit is attached).
  `reduceOnly` is checked against open positions first. `reduceOnly` + `positionId` (the dealId) closes that deal with a
  market order.
- `CancelOrder` deletes a working order. `EditOrder` amends its level, stops and time in force; size and direction cannot
  change.
- `FetchOrders` = pending working orders only: IG keeps no order history. `FetchOrder` also finds open positions, and
  confirmations only for deals created by this process.
- Positions: one per deal, no per-deal P&L (see the balance).
- Balance: Total = balance + P&L, Used = margin deposit, Free = available.

## Streams
Order book (one level) and own trades (fills on open and close; amendments and partial closes are not reported). Changing
the watched set re-creates the session; IG limits concurrent subscriptions.

## Errors and limits
Historical allowance exhausted is `CodeForbidden`, other allowances `CodeRateLimit`; 5xx on trading is
`CodeExecutionUnknown`. IG allows 30 non-trading and 100 trading requests per minute per account (live; demo fewer);
requests are spaced 2 s (reads) / 0.6 s (trading).

## Verification
Live only the rejection paths on demo (wrong API key, wrong streaming token). Fixtures follow the documented schemas; none
was captured from a real account. `BANEXG_LIVE=1 go test -run Live ./exchanges/ig/`; the read-only account test needs
`IG_API_KEY`, `IG_USERNAME`, `IG_PASSWORD` (demo) and optional `IG_ACCOUNT_ID`.

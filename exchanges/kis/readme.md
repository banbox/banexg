# kis

Korea Investment & Securities KIS Developers Open API: KOSPI and KOSDAQ stocks over REST and WebSocket, production and VTS paper trading.

## Markets and symbols

- `005930.KS` is KOSPI (`ExgReal` XKRX), `247540.KQ` is KOSDAQ (`ExgReal` XKOS, the KOSDAQ segment of the Korea Exchange; `Market.Calendar` XKRX, the one KRX calendar). Market.Asset is `stock` (`etf` for the EF/EN groups). Quote is KRW.
- Time zone `Asia/Seoul`; sessions: open auction 08:30-09:00, regular 09:00-15:20, close auction 15:20-15:30. Amounts are shares (`Precision.Amount` 1); `Market.Stock` has `LotSize` (the trading unit of the master file, 1 today; an order that is not a whole number of units is rejected) and `ISIN`; prices follow the KRX tick table.
- Markets come from the KRX master files. `banexg.OptHosts: {"master": url}` overrides the source; `banexg.OptSymbols` seeds a fixed list and skips the download (no ISIN). Halted rows are inactive.
- Venues: KRX (default), NXT (Nextrade) and SOR (integrated). Set the option `Exchange` or the per-call param `exchange`.

## Credentials and options

Apply for an app key pair on the KIS Developers portal (separately for paper trading).

| Option | Meaning |
| --- | --- |
| `ApiKey` / `ApiSecret` | app key / app secret of the environment |
| `UID` | account `12345678-01` (CANO-ACNT_PRDT_CD) |
| `HtsId` | HTS id, needed only by `WatchMyTrades` (option or per-account credential key) |
| `Exchange` | default venue: `KRX` (default), `NXT`, `SOR` |
| `Symbols` | fixed market list |

`Env: "test"` selects VTS paper trading (its own keys and account, 1 request per second).
The access token is cached per account and renewed automatically (KIS issues at most one per minute).

## Features

- Data: tickers (one request per symbol; upper/lower limits, no bid/ask), order book (10 levels), OHLCV (`Nm`, `Nh` built from the 1m chart, production only; `1d`; `1w`, `1M` aggregated from daily), trading calendar (production only).
- Account: balance (KRW), positions (`Frozen` = quantity - orderable quantity).
- Orders: create, cancel, edit, query.
- Streams: order book, trades, own trades. One connection per app key, at most 41 registrations.

## Orders

- Order id is KIS `ODNO`. `EditOrder` changes price and quantity only and returns the new ODNO.
- Types: `limit`, `market`. `timeInForce`: `DAY` (default), `IOC`, `FOK`. Other kinds go through `params["ordDvsn"]` (raw ORD_DVSN code).
- `triggerPrice` (condition price) requires a conditional `ordDvsn`; with a plain division it is rejected.
- Params: `exchange` (KRX/NXT/SOR), `sellType` (SLL_TYPE of sells: 01 default, 02, 05). `exchange` is a routing code, not `session`.

## Limits

- Day orders only: no GTC/GTD, no clientOrderId, postOnly or reduceOnly.
- Intraday bars only in production. `AdjPost` is unsupported; `AdjPre` uses the KIS adjusted price.
- No overseas stocks, no corporate actions, no OHLCV or balance streams.
- Late openings (exam days) are not reported by `FetchCalendar`.
- `FetchCalendar` serves the one KRX calendar: `market` is a `.KS`/`.KQ` symbol, `XKRX`, `XKOS`, `KRX` or empty; anything else is `CodeUnsupportMarket`. Days are ascending, unique, bounds are inclusive Seoul dates; only the days KIS answers are returned.
- `Market.Rules.PriceLimit` is set (the day's limits are in `Ticker.UpperLimit/LowerLimit`); other rule fields are not reported by KIS.

## Verification

Live without credentials only: a bogus key is refused and the master files download. Account, trading, quotes and streams have never run with a real key (offline tests only). `BANEXG_LIVE=1 go test ./exchanges/kis -run Live`.

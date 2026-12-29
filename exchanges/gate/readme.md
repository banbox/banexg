# Gate (APIv4)

`bex.New("gate", opts)`. Markets: spot `BTC/USDT`, USDT perpetuals `BTC/USDT:USDT` (`linear`), BTC-settled perpetuals `BTC/USD:BTC` (`inverse`).

## Features

Market data (including mark/index klines on contracts via `priceType`), funding rates, balance, positions, orders (create/edit/cancel/query), my trades, income history (futures only), leverage and risk tiers, margin mode, websocket order books (top-N snapshots), trades, klines, mark price (futures), my trades, balance, positions, account config.

## Credentials and testnet

`ApiKey`, `ApiSecret` (Gate API v4 key). `Env: "test"` uses the Gate testnet (testnet key): spot and USDT futures only; BTC futures markets are skipped.

## Params

| key | where | meaning |
|---|---|---|
| `market` | queries without symbol | `spot`/`linear`/`inverse` |
| `accountType` | spot create/query/balance | `spot`, `margin`, `cross_margin`, `unified` (default for unified accounts; replaces `acctType`) |
| `triggerBy` | futures trigger orders | `last` (default), `mark`, `index` |
| `expiration` | trigger orders | lifetime in seconds |
| `marginMode` | `SetLeverage` | `cross`/`isolated`, default the current position's mode |
| `algoOrder` | `FetchOpenOrders` and other order queries | price-triggered orders |
| `fullSnapshot` | open orders | fail instead of returning partial pages |
| `until` | history | end time, ms |

Other keys pass through to Gate (`stp_act`, `status`, `page`, ...).

## Order notes

- Types: `market`, `limit`, `stop_market`, `stop_limit`, `take_profit_market`, `take_profit_limit`; one trigger per order (`triggerPrice`, `stopLossPrice` or `takeProfitPrice`).
- `timeInForce`, `postOnly`, `reduceOnly`, `closePosition`, `positionSide` (`long`/`short`, dual mode: buy+short and sell+long close) are supported.
- Amounts are base units on linear (converted to contracts) and contract counts on inverse.
- Spot market buys are sized in quote: pass `cost` or a price.
- Trigger order ids are prefixed `algo:`. Futures trigger orders are always reduce-only, take no custom client id, no `postOnly` and no other time in force, and cannot be amended.
- Client order ids are normalized to `t-` plus at most 28 chars of `[0-9A-Za-z_.-]`. Gate accepts duplicates on futures.
- History queries return ascending rows: with `since` the oldest `limit` rows of the range, without it the newest.

## Limitations

- Futures order rows of the REST API carry fee rates only: `FetchOrder` with `ParamCompleteOrder` sums the fee from the order's fills. `Order.Fee` / `WatchMyTrades` fees of futures come from the `fee` field of the `futures.orders` push (documented, not verified).
- Order books have no incremental stream or sequence check.
- One watch call may only mix symbols of one market type.
- `my_trades_timerange` (used with `since`/`until`) can lag a fill by about a second.

## Verification (testnet, 2026-12-08, before the latest order-param refactor)

Verified with USDT perpetuals, one-way mode, non-unified account: balances, positions, leverage and cross/isolated switching, limit create/query/amend/cancel, IOC/FOK/post-only, market open and reduce-only close, fills and income paging, stop/take-profit orders, funding, error mapping, private and public websockets. Spot: read-only queries, price orders and the insufficient-funds error.

Not verified: spot fills and spot private ws, hedge mode, unified accounts, BTC futures, production private endpoints.

Testnet tests: `BANEXG_LIVE=1 GATE_TEST_KEY=... GATE_TEST_SECRET=... go test ./exchanges/gate -run TestTestnet -v`.

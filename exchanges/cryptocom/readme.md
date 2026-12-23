# Crypto.com Exchange (API v1)

`bex.New("cryptocom", opts)`.

## Markets
| id | symbol |
|---|---|
| `BTC_USDT` | `BTC/USDT` (spot) |
| `BTCUSD-PERP` | `BTC/USD:USD` (linear perpetual) |
| `BTCUSD-261225` | `BTC/USD:USD-261225` (future) |

Non-crypto underlyings (e.g. `TSLAUSD-PERP`) have `Asset=cfd`: like other lot-quoted instruments their amounts stay in contracts of `ContractSize` units (every `contract_size` is 1 today).

## Features
Market data, funding rates, create/edit/cancel/query orders, my trades, balance, positions; websocket order books (depth 10/50), trades, klines, mark price, my trades, balance. Not supported: leverage or margin-mode management, income history, position stream, options/warrants, OTO/OCO/list orders, transfers.

## Credentials and testnet
`ApiKey`, `ApiSecret`. `Env: "test"` selects the UAT sandbox.

## Order notes
- Types: `market`, `limit`, `stop_market`, `stop_limit`, `take_profit_market`, `take_profit_limit`; one trigger per order. A plain `triggerPrice` on `market`/`limit` is a stop loss.
- `postOnly`, `timeInForce` (GTC/IOC/FOK), `clientOrderId` (max 36 chars); `reduceOnly` on contracts only.
- `cost`: market buy spending a quote amount.
- Orders are asynchronous: `CreateOrder` returns `open`, `CancelOrder` returns `canceling`.
- `EditOrder` needs both amount and price.
- Trigger orders live in a separate API: pass `algoOrder: true` to `CancelOrder`/`FetchOrder`; `fullSnapshot: true` adds them to `FetchOpenOrders`.

## Limits
- Order and trade history cover about a day per call at 1 request/s; paged backwards day by day (30 days without `since`).
- At most 300 candles per call.
- Default contract fees are placeholders.

## Verification
Public data only. Private REST/websocket were never run with a key (signature vectors and recorded samples only); the book checksum is not verified.

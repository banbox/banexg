# HTX (formerly Huobi)

`bex.New("htx", opts)`. Markets: spot `BTC/USDT`, USDT perpetuals `BTC/USDT:USDT` (`linear`), and, partially, coin-margined perpetuals `BTC/USD:BTC` (`inverse`, not loaded by default: add it to `CareMarkets`).

## Support

| area | status |
|---|---|
| Spot REST: markets, tickers, klines, depth, balance, orders, fills | yes |
| Linear: the same plus positions, leverage, funding | yes |
| Public ws: order book, trades, klines | spot, linear, inverse |
| Private ws | spot: fills, balance. Linear: fills, balance, positions, account config |
| Trigger orders | spot stop-limit; linear trigger / stop-loss / take-profit |
| Inverse | market data, funding, create/cancel/query/open orders only (no history, fills, balance, positions, leverage, triggers, private ws) |
| Not supported | `EditOrder` (no confirmed native endpoint), income history, mark price ws, leverage brackets, delivery contracts, unified account (UTA), margin, trailing stops |

## Credentials

`ApiKey` and `ApiSecret` from HTX API management. There is no testnet: `Env: "test"` is rejected.

## Params

| key | where | meaning |
|---|---|---|
| `marginMode` | linear create | `cross` (default) / `isolated` |
| `leverage` | inverse create | required: the leverage set for the contract (replaces `lever_rate`) |
| `offset` | inverse create | `open` (default) / `close` (default with `reduceOnly`) |
| `triggerDirection` | spot trigger orders | `up`/`down`, overrides the side-derived direction (replaces `operator`) |
| `states` | `FetchOrders` | order states, default all finished ones |
| `algoOrder` | linear FetchOrder/CancelOrder/FetchOpenOrders/FetchOrders | target trigger orders |
| `cost` | spot market buy | quote amount |
| `market`, `until` | queries | market type without symbol; end time ms |

## Order notes

- Types: `market`, `limit`, `stop_*`, `take_profit_*`; one trigger per order (`triggerPrice`, `stopLossPrice`, `takeProfitPrice`). Options a market cannot express are errors.
- Spot: market buys need `cost` or a price. Spot triggers need a limit price (no stop-market) and take GTC or FOK only. Cancels are asynchronous (`canceling`).
- Linear: amounts are base units. `clientOrderId` must be a positive integer (spot: up to 64 chars). Hedge mode needs `positionSide`. Triggers cannot be post-only; their ids are prefixed `algo:`. A triggered algo order reports `filled`.
- Inverse: order, trade and book amounts are **contracts** (BTC 100 USD, others 10 USD each); kline and ticker base volume is in **coin**, quote volume in USD; no trigger orders; `FetchOpenOrders` needs a symbol (one page).
- `FetchOpenOrders` returns one page (spot 500, linear 100). `FetchOrders` needs a symbol and covers a window (default 48h; spot windows at most 48h). `FetchMyTrades` behaves alike (linear 3 days).

## Verification

Public REST/ws smoke tests run live (`BANEXG_LIVE=1`), plus bad-key checks showing signed requests reach the private REST and ws endpoints. **No private feature was exercised with a real account**; private push and trigger order field shapes are inferred from docs and ccxt.

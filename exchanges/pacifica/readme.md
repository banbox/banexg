# Pacifica

Solana perpetual DEX. `bex.New("pacifica", opts)`. Docs: https://docs.pacifica.fi/api-documentation/api

## Markets

USDC linear perpetuals `BTC/USDC:USDC` and spot `SOL/USDC`. Amounts are base units; funding is hourly.

## Credentials and options

- `ApiKey`: main account address (base58); optional when the secret is the account's own key. Alone it is read-only.
- `ApiSecret`: base58 private key (64-byte keypair or 32-byte seed). If it differs from `ApiKey` it acts as an agent wallet.
- `ApiConfigKey`: optional API Config Key raising the REST rate limit (not applied to websocket), per account entry or top level.
- `RecvWindow`: signature expiry window ms, default 5000.
- `Env: "test"`: testnet.

## Features

Market data (order book 10 levels), funding, leverage brackets; balance, positions, my trades, income history, `SetLeverage`, `SetMarginMode`; create/edit/cancel/query orders; websocket books, trades, klines, mark price, my trades, balance, positions.

Not supported: TWAP, vaults, subaccounts, withdrawals, batch orders, position TP/SL, unwatching private streams.

## Order notes

- Types: `market`, `limit`, `stop_market`, `stop_limit`. No `take_profit_*` types: attach `takeProfitPrice` / `stopLossPrice` to a market or limit order (not on spot). `triggerPrice` requires a `stop_*` type.
- `timeInForce` GTC/IOC/PO/TOB, `postOnly` (limit only), `reduceOnly` (perps only).
- `clientOrderId`: full UUID; order ids are integers, and a UUID passed as id means the client id.
- `slippage`: market orders, **ratio**, default 0.005 (replaces `slippagePercent`).
- `triggerBy`: `last` (default), `mark`, `mid` (replaces `triggerPriceType`).
- `goodTillDate`: limit order expiry (replaces `orderExpiry`).
- Cancel a stop order with `algoOrder: true`.
- `EditOrder` requires a price.
- Create returns only the id (order reported open and unfilled).

## Limits
- The venue counts both sides of every match in candle and 24h volumes; the adapter halves them to match the trade stream.

- Tickers have no last trade: `Last` is the mid price.
- `FetchOrders` filters account history locally.
- `WatchBalance` equity includes spot holdings, unlike `FetchBalance`'s perp view.

## Verification

Signing matches the official python-sdk; public REST/ws have live tests. **No private or trading endpoint or private stream was verified** (including response shapes and order edit).

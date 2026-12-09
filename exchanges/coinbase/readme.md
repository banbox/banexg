# Coinbase (Advanced Trade v3, spot)

`bex.New("coinbase", opts)`. Spot only (`BTC/USD` = product `BTC-USD`); US futures and international perpetuals are not implemented. Markets and public data load without keys.

## Features

- Market data: tickers (`FetchTickers` has no bid/ask), OHLCV 1m 5m 15m 30m 1h 2h 4h 6h 1d (no quote volume), order book.
- Account: balance, create/edit/cancel/query orders, my trades.
- WebSocket: order books (full depth), trades, klines (**5m only**), my trades (from order updates).
- Not available: positions, leverage, funding, mark price, income, balance stream.

## Credentials

A CDP API key (Coinbase Developer Platform) with `view` and, for trading, `trade` permission:

- `ApiKey`: the key name, `organizations/{org}/apiKeys/{key}`.
- `ApiSecret`: the private key PEM (literal `\n` escapes accepted).

Create an **ECDSA** key. Ed25519 keys are accepted but unverified, and the docs say they are not supported.

## Testnet

`Env: "test"` uses the Coinbase sandbox: a static mock of accounts and orders; websockets stay on production.

## Orders

- Types: `market`, `limit`, `stop_limit`, `take_profit_limit`. There are no stop-market orders.
- `timeInForce`: GTC, IOC, FOK, GTD (limit); market orders may use FOK. `postOnly` is GTC/GTD limit only.
- `goodTillDate` (unix ms) with `timeInForce=GTD` (replaces `endTime`).
- `triggerPrice`/`stopLossPrice`/`takeProfitPrice` make a stop-limit (GTC or GTD); `price` is the limit price; `triggerDirection` overrides the derived direction.
- `cost`: market order sized in quote currency.
- `clientOrderId` defaults to a random UUID. Fetching by client id is not supported.
- Other params pass through (`retail_portfolio_id`, ...).
- `CreateOrder` returns an order built from the request (`open`); use `FetchOrder` for the real state. `CancelOrder` returns `canceling`. `EditOrder` works only on open GTC limit orders.
- Default fees are the lowest-volume tier (taker 1.2%, maker 0.6%); override with `Fees`.

## Notes

- A websocket sequence gap resubscribes all channels; fills missed in the gap are not reported.

## Verification

Public data is covered by live smoke tests. Private endpoints and the user stream were never exercised (no keys); they follow the OpenAPI spec and sandbox samples.

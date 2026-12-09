# MEXC

`bex.New("mexc", opts)`. Spot `BTC/USDT` (id `BTCUSDT`), linear perpetuals `BTC/USDT:USDT` (`BTC_USDT`), inverse perpetuals `BTC/USD:BTC` (`BTC_USD`). Only perpetual contracts are loaded. Linear amounts are base units; inverse amounts are contract counts (`ContractSize` is the USD value).

## Features

- Market data, funding rates, balance, positions, `SetLeverage`, create/cancel/query orders, `EditOrder` (futures limit orders only), `FetchMyTrades`.
- WebSocket: order books, trades, klines, mark price (futures), my trades, balance, positions (futures).
- Not supported: trigger/stop/TP-SL orders, margin, transfers/withdrawals, account config watcher, leverage brackets, income history.

## Credentials

`ApiKey`, `ApiSecret`; no passphrase. There is no sandbox: `Env: "test"` is rejected. Futures trading requires KYC and excludes innovation-zone pairs; spot API trading depends on the key's symbol permissions.

## Params

- `cost`: spot market buy, quote amount (default amount*price).
- `leverage`: futures order leverage, required for isolated margin. `marginMode`: `cross` (default) / `isolated`. On `SetLeverage`, `marginMode` applies to sides without a position.
- `states`: futures `FetchOrders` state codes, default `1,2,3,4,5` (all).

## Order notes

- Types: `market`, `limit`; `timeInForce` GTC/IOC/FOK; `postOnly`.
- Futures open/close is derived from `side` with `reduceOnly` / `positionSide`.
- Spot klines have no 3m/2h. Spot order and trade history need a symbol and only cover recent data (about 7 days / 1 month).

## WebSocket

- One watch call must not mix spot and contract symbols. Spot has no mark price or position stream.
- Order book limit 0 means 20 levels; above 20 an incremental book is synced from a REST snapshot. Books are updated in place: lock `Asks.Lock`/`Bids.Lock` while reading.
- Spot allows 30 subscriptions per connection; more are spread over up to 5 connections.

## Verification

Public endpoints and streams only. Signed REST and private streams were never run against a real account (frame shapes follow the docs, ccxt and the official proto files).

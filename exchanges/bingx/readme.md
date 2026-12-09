# BingX

`bex.New("bingx", opts)`.

## Markets
- Spot `BTC/USDT` and USDT/USDC linear perpetuals `BTC/USDT:USDT`, `BTC/USDC:USDC`. Spot and swap share the id `BTC-USDT`.
- Not supported: coin-M, standard futures, margin, options.

## Features
Market data, funding rates, balance, positions, `SetLeverage`, `SetMarginMode` (swap), create/cancel/query orders, `EditOrder` (swap, quantity only), my trades; websocket order books, trades, klines, my trades, balance, positions, account config. No income history, leverage brackets or mark price stream.

## Credentials and testnet
`ApiKey`, `ApiSecret`. `Env: "test"` switches to the VST simulation hosts.

## Params
- `cost`: spot market buy quote amount (default amount*price).
- `positionSide`: swap position side; by default follows the account's position mode (auto-detected).
- `triggerBy`: swap trigger source `last`, `mark`, `index` (replaces `workingType`).
- `currency`: `USDT`/`USDC` for swap order and fill history. `orderId`: only fills of this order (`FetchMyTrades`).
- `status`: spot `FetchOrders` filter `FILLED`, `CANCELED`, `FAILED`.
- `SetLeverage` `positionSide`: `long`/`short`/`both`, default all sides of the position mode.

## Order notes
- Order types are `market` and `limit` only. Swap conditional orders come from one of `stopLossPrice`, `takeProfitPrice`, `triggerPrice`; spot has no trigger orders.
- `reduceOnly` (swap) picks the opposite position side in hedge mode.
- Client order id: at most 40 chars.

## Limits
- Swap order and fill history cover at most 7 days per call; spot history pages 100 rows.
- Spot kline stream: 1m 5m 15m 30m 1h 1d only; depth levels 5/10/20/50/100.

## Verification
Public data is smoke tested live. Private REST and private streams were never run with a real key. The planned item-by-item cross-check against ccxt is incomplete.

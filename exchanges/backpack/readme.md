# Backpack

`bex.New("backpack", opts)`. Spot and USDC perpetuals of one unified margin account. Docs: https://docs.backpack.exchange

## Markets

`SOL/USDC` (spot), `SOL/USDC:USDC` (perpetual, amounts in base units), tokenized stocks such as `MU.US/USDC`. Dated, prediction, IPERP and RFQ markets are not loaded.

## Features

- Market data (tickers have no bid/ask), OHLCV (`priceType` = `mark`/`index`; at most 2000 candles per request), order book, funding.
- Balance, positions (always cross), income history (funding only), orders, my trades, create and cancel.
- Websocket: order books, trades, klines (no quote volume), mark price, my trades, balance, positions.
- Not supported: order edit, per-symbol leverage or margin settings, batch orders, RFQ, withdrawals, borrow/lend execution. There is no testnet.

## Credentials

- `ApiKey`: base64 Ed25519 **public** key shown when creating the key.
- `ApiSecret`: base64 Ed25519 private key (32-byte seed; 64-byte seed+public also accepted).
- Option `RecvWindow`: signature window ms, default 5000, max 600000.

## Order notes

- Types: `market`, `limit`; conditional orders via `triggerPrice` / `stopLossPrice` / `takeProfitPrice` (one).
- `clientOrderId` **must be a decimal uint32**.
- `timeInForce` GTC/IOC/FOK, `postOnly`, `reduceOnly` (perpetuals).
- `cost`: market order quote quantity (amount is ignored).
- `triggerBy`: `last`, `mark`, `index`. `selfTradePrevention`: native value.
- Sent as is: `stopLossTriggerPrice`, `stopLossTriggerBy`, `stopLossLimitPrice`, `takeProfitTriggerPrice`, `takeProfitTriggerBy`, `takeProfitLimitPrice`, `autoBorrow`, `autoBorrowRepay`, `autoLend`, `autoLendRedeem`, `slippageTolerance`, `slippageToleranceType`.
- Order history has no time filter: `since`/`until` apply to pages read newest first (max 10000 rows).
- Non-post-only orders are delayed 100 ms by the exchange.

## Limits

1000 weight/min per account, 2000 requests/min per IP, history 60 per 2 min. An `ExecutionUnknown` error means the order may exist: look it up by client id.

## Verification

Public data is smoke tested live. Private REST and streams were **not** verified against a real account.

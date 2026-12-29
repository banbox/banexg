# Extended (formerly X10)

Perpetual DEX with Starknet order signing. `bex.New("extended", opts)`. Docs: https://api.docs.extended.exchange

## Credentials

- `ApiKey`: API key.
- `ApiSecret`: Stark private key (hex) of the sub-account.
- `UID` (optional): vault / position id, looked up when empty.
- `Env: "test"`: Sepolia testnet.

## Markets and features

- Perpetuals only, `BTC/USD:USD` (`BTC-USD`); spot is not loaded.
- Market data, OHLCV (`priceType` = `last` default, `mark`, `index`), funding (hourly).
- Balance, positions, account access, orders, my trades, create/edit/cancel.
- Websocket (one connection per symbol): order books, trades, mark price, my trades, balance, positions.
- Not supported: leverage setting, income history, kline stream, attached or position TP/SL, TWAP, transfers/withdrawals.
- Candle and 24h volumes of the venue are twice the public trades (both sides); the adapter halves them.

## Order notes

- Types: `market`, `limit`, `stop_market`, `stop_limit`, `take_profit_market`, `take_profit_limit`.
- `triggerPrice`/`stopLossPrice`/`takeProfitPrice` (one); SL/TP price params make the order reduce-only. Conditional orders cannot be post-only.
- `triggerBy`: `last` (default), `mark`, `index`; `triggerDirection`: override.
- `slippage`: market order price bound around the best opposite price, default 0.0075; an explicit price is the worst price.
- `fee`: highest accepted fee rate, default 0.0005.
- `goodTillDate`: expiry, default 27 days.
- `selfTradePrevention`: `DISABLED`, `ACCOUNT` (default), `CLIENT`.
- Old keys `triggerPriceType`, `expiryEpochMillis`, `selfTradeProtectionLevel` are rejected: use `triggerBy`, `goodTillDate`, `selfTradePrevention`.
- `clientOrderId` defaults to the order hash.
- `EditOrder` sends a replacement with a new id. `CancelOrder` returns `canceling`.
- RFQ markets use the RFQ endpoint (no post-only).
- Default fees: taker 0.035%, maker 0.

## Verification

Order bodies and signatures match the official SDK; public endpoints have live smoke tests. **Private endpoints were never called with a real key.**

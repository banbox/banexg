# Lighter

zk order book DEX. `bex.New("lighter", opts)`. Docs: https://apidocs.lighter.xyz

## Markets

Perpetuals `ETH/USDC:USDC`; spot `ETH/USDC` is **market data only**. Delisted markets stay listed with `Active=false`.

## Credentials

- `UID`: account index. Alternatively `ApiKey`: the L1 address (`0x...`), resolved to its master account.
- `ApiSecret`: API private key, hex (32 bytes ECDSA or 40 bytes Schnorr).
- Option `ApiKeyIndex`: API key slot 4..254 (per account entry or top level; replaces passing it as `UID`).
- Balance, positions and their streams need no secret.
- `Env: "test"`: testnet.

The docs say mainnet accepts Schnorr API keys only.

## Features

Market data (REST book aggregated from the top 250 orders per side), funding, leverage limits; balance, positions, orders, my trades; create/edit/cancel; `SetLeverage` (`marginMode` `cross` default / `isolated`); websocket books, trades, klines, mark price, my trades, balance, positions.

Not supported: spot orders, approve agent / withdraw / transfer, income history, FOK, TWAP, OCO/bracket groups, batch sends.

## Params and order notes

- Types: `market`, `limit`; stop-loss / take-profit through `stopLossPrice` / `takeProfitPrice` / `triggerPrice`.
- `timeInForce` GTC/IOC, `postOnly` (plain limit only), `reduceOnly`.
- `clientOrderId`: integer in 1..2^48-1.
- `slippage`: worst price band of market-style orders, default 0.05; 0 uses the given price as is.
- `goodTillDate`: expiry of resting orders, default 28 days (replaces `orderExpiry`).
- `apiKeyIndex`, `accountIndex`: per-call override.
- Sends are only queued: `CreateOrder` returns the client order index as the id; cancel/edit/fetch accept either index.
- Standard accounts get 60 requests per minute; default fees are zero (set `Fees` for premium accounts).

## Verification

Public mainnet data and public streams are tested live. Signing matches the official lighter-go offline (both key types). **No order was ever sent**; private streams are untested live.

# Hyperliquid

On-chain perpetual (and spot) DEX. `bex.New("hyperliquid", opts)`.

## Credentials and options

- `ApiSecret`: private key (hex) of the signer: master key or an approved API wallet.
- `ApiKey`: account address that is queried; defaults to the signer address. Set it when signing with an API wallet.
- `Env: "test"`: testnet.
- `VaultAddress`: all signed actions act for this vault / sub-account (per account entry or top level).
- `ExpiresAfter`: signed actions are rejected if they arrive later than now + this window (ms).

## Symbols

- Perps `BTC/USDC:USDC`; spot `PURR/USDC`. Spot calls without a symbol while in contract mode need param `market: "spot"`.
- Price: at most 5 significant figures (integers always valid); size step from `szDecimals`.

## Features

Market data, last prices, OHLCV (latest 5000 candles), funding, leverage brackets, balance, positions, orders, fills (last 10000), income history, create/edit/cancel, `SetLeverage`, `SetMarginMode`, websocket books/trades/klines/mark price/my trades/balance/positions/account config, `ApproveAgent`, `TransferInternal` (USDC perp/spot), `Withdraw` (USDC).

Not supported: HIP-3 builder dex trading and builder fees, isolated margin adjustment, scheduled cancel, spot/token transfers, ticker bid/ask.

## Params

| param | where | meaning |
| --- | --- | --- |
| `slippage` | market orders | price band ratio, default 0.05 (market = IOC around mid) |
| `grouping` | CreateOrder | `na` (default), `normalTpsl`, `positionTpsl` |
| `vaultAddress`, `expiresAfter` | signed calls | per-call override (`expiresAfter` is absolute ms) |
| `dex` | FetchBalance / FetchPositions | perp dex, default the main one |
| `internal` | Withdraw | send USDC to another Hyperliquid account |
| `leverage` | SetMarginMode | required if the current leverage is unknown |

## Order notes

- Types: `market`, `limit`, `stop_market`, `stop_limit`, `take_profit_market`, `take_profit_limit`. `triggerPrice` needs a `stop_*`/`take_profit_*` type.
- `timeInForce` GTC/IOC/PO, `postOnly` (resting limit only), `reduceOnly` (perps only).
- `clientOrderId`: `0x` + 32 hex chars; also usable to cancel.
- IOC partial fills report `canceled`. `EditOrder` may return a new order id. Websocket fill state is inferred from order updates.
- Unified / portfolio-margin accounts hold collateral in spot balances.

## Verification

Signing matches official SDK vectors. Live tests are read-only (mainnet public data, testnet throwaway wallet). No order, transfer or withdrawal has been executed live.

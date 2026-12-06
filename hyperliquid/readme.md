# Hyperliquid

Hyperliquid adapter implementing `banexg.BanExchange` plus `banexg.OnchainExchange` (wallet crypto from the `onchain` package). REST via `POST /info` and `POST /exchange`, WebSocket via `wss://api.hyperliquid.xyz/ws`.

## Credentials and options

- `ApiKey`: account (master) address, the address that is queried. If empty, the signer address is used.
- `Secret`: private key of the signer (master key or an approved API wallet).
- `Env: "test"` selects testnet (`api.hyperliquid-testnet.xyz`).
- `VaultAddress`: act on a vault or sub-account. `ExpiresAfter`: ms offset added to now as `expiresAfter` on L1 actions.

## Symbols

- Perps: `BTC/USDC:USDC`, asset index = perp index. Spot: `PURR/USDC`, asset = 10000 + spot index (wire coin `@N`).
- Spot symbols in contract mode need `banexg.ParamMarket: "spot"` in params.
- Amount precision = `szDecimals`; price: at most 5 significant figures and at most 6 (perp) / 8 (spot) minus `szDecimals` decimals; integer prices are always valid.

## Params

| param | where | meaning |
| --- | --- | --- |
| `slippage` | CreateOrder (market) | max slippage ratio, default 0.05; market = IOC at mid*(1±slippage) |
| `grouping` | CreateOrder | `na` (default), `normalTpsl`, `positionTpsl` |
| `vaultAddress`, `expiresAfter` | any signed call | per-call override (absolute ms for expiresAfter) |
| `dex` | FetchBalance/Positions | perp dex name, default main dex |
| `internal` | Withdraw | send USDC to another Hyperliquid address (usdSend) instead of withdraw3 |
| `leverage` | SetMarginMode | leverage sent with the mode when none is cached |

Orders: limit with Gtc/Ioc/Alo (`timeInForce`, `postOnly`), `reduceOnly`, `stopLossPrice`/`takeProfitPrice`/`triggerPrice` triggers, client id as `0x` + 32 hex (`clientOrderId`). Trading requests are never retried.

## Supported

Markets, tickers, last prices, order book, OHLCV (latest 5000 candles, paginated), funding rate and history, leverage brackets and `CalcMaintMargin`, balance, positions, orders (open/history/single with fills), fills via `FetchMyTrades` (`userFillsByTime`, 2000 per request paged by time, last 10000 fills, optional symbol; no live test as fills are private), income history (funding, realized pnl, commission), CreateOrder, EditOrder, CancelOrder (oid or cloid), SetLeverage, SetMarginMode, WebSocket (l2Book, trades, candle, mark price, orderUpdates, userFills, clearinghouseState, spotState), OnchainExchange: ApproveAgent, TransferInternal (USDC perp/spot), Withdraw (USDC).

## Not supported / gaps

HIP-3 builder dexes and builder fees, isolated margin adjustment, scheduleCancel, spotSend/sendAsset, ticker bid/ask, non-USDC transfers. IOC partial fills are reported as canceled. WebSocket fill state is inferred from orderUpdates sizes. Unified/portfolio-margin accounts hold collateral in spot balances.

## Tests

`go test ./hyperliquid` runs offline tests (signing against official SDK vectors, fake HTTP server, ws handlers). `BANEXG_LIVE=1` adds read-only live smoke tests (mainnet public data, testnet throwaway wallet); no orders are placed.

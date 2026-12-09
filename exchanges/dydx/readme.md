# dYdX v4

Cosmos appchain DEX, perpetuals only (`BTC/USDC:USDC` = `BTC-USD`). `bex.New("dydx", opts)`. Orders are signed transactions broadcast to a node.

## Features

- Market data, OHLCV (1m..1d), funding; balance, positions, orders, my trades, account access; `CreateOrder`, `CancelOrder`.
- Websocket: order books, trades, klines, my trades, positions.
- Not supported: stop / take-profit orders, order edit, balance stream, leverage or margin mode, transfers.

## Credentials

- `ApiSecret`: private key (hex) or BIP39 mnemonic of the trading wallet (the mnemonic is not checksum validated).
- `ApiKey`: the `dydx...` address. Alone it gives read-only access; with a secret it must match it (permissioned keys are not supported).
- `UID`: subaccount number, default 0. Isolated positions live in subaccounts >= 128.
- `Env: "test"`: testnet. Option `ChainId` overrides the chain id.

## Params

| param | where | meaning |
| --- | --- | --- |
| `subaccount` | account calls, orders | subaccount number (overrides `UID`) |
| `goodTillDate` | long-term order / its cancel | expiry, unix ms; default 30 days, at most 95 (replaces `goodTilSeconds`) |
| `shortTerm` | CreateOrder | limit order valid for a few blocks |
| `goodTilBlock` | short-term orders and cancels | last block |
| `orderFlags` | CancelOrder by `clientOrderId` | 0 short-term, 64 long-term (default) |
| `slippage` | market orders | band around the oracle price, default 0.05 |

## Order notes

- Types: `market`, `limit`. `postOnly`, `reduceOnly`, `timeInForce`; `clientOrderId` must be a uint32 (random if absent).
- Market orders are short-term IOC limits at the protection price. IOC/FOK limits are short-term; GTC and post-only are long-term.
- A successful create only means the node accepted the transaction (CheckTx); confirm with `FetchOrder` or the websocket.
- Ticker `MarkPrice` is the oracle price; pushed positions have no mark price.

## Verification (testnet, 2026-12-08)

Verified: account query, signed broadcast of long- and short-term orders and cancels, CheckTx errors, private subscription. These runs predate the credential/param renames.

**Not verified** (the faucet never funded the address): balances and positions with funds, resting orders, fills, market order round trip, private pushes.

Run: `DYDX_TEST_MNEMONIC=... go test ./exchanges/dydx -run TestLivePrivate -v` (needs native token and USDC on subaccount 0).

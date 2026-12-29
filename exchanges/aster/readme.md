# Aster

Perpetual and spot DEX (off-chain matching, wallet signed), Binance-like API v3. `bex.New("aster", opts)`.

```go
exg, err := bex.New("aster", map[string]interface{}{
    banexg.OptApiKey:    "0xMasterWallet",   // optional
    banexg.OptApiSecret: "0xAgentPrivateKey",
})
```

## Markets and features

USDT perpetuals `BTC/USDT:USDT` and spot `BTC/USDT`. Market data, funding; balance, positions, create/edit/cancel/query orders, my trades, income, leverage and margin mode, account access; websocket order books, trades, klines, mark price, futures user data. On-chain actions: `WalletAddress`, `AccountAddress`, `ApproveAgent`, `TransferInternal` (spot <-> perp), `Withdraw`.

Not available: inverse, margin, options/greeks, currencies, Binance archive and derivatives metrics; spot private websocket is not wired.

## Credentials

- `ApiSecret`: private key (hex) of the signing wallet, either the master wallet or an approved agent (create one at https://www.asterdex.com/en/api-wallet). `ApproveAgent` needs the master key.
- `ApiKey`: master wallet address the signer acts for; defaults to the signer.
- `Env: "test"`: testnet.

## Params and order notes

- Order behaviour follows Binance (see `../binance/readme.md`): types `market`, `limit`, `stop_*`, `take_profit_*`, `trailing_stop_market`; trigger orders go to the ordinary order endpoint.
- `triggerBy` (futures: `last`/`mark`), `callbackRate` (trailing percent).
- `ApproveAgent`: `expired` (unix ms, default one year), `canSpotTrade`, `canPerpTrade` (default true), `canWithdraw` (default false, needs `ipWhitelist`), `ipWhitelist`.
- `Withdraw`: `chainId` (1 ETH, 56 BSC default, 42161 Arbitrum), `fee` (default estimated gas).
- `FetchAccountPositions` fails if the account lists a symbol missing from the market list; `FetchPositions` is unaffected by default.
- Fees are public defaults (maker 0.01% / taker 0.035%).

## Klines just after the close

The REST klines of a just-closed bar can be missing or partial (open tick only, zero volume) for tens of seconds: sampled 2026-12 on futures 1m, several bars out of each run still differed 25 s after the close and were final at 45 s. The row gives no hint (`closeTime` is the bar end either way, and `count` is partial too). Do not treat a bar as final right after its close: refetch at least one minute later (or re-read the last bars on the next fetch).

## Verification

Public data only. Not verified (no funds): order placement including trigger orders, `ApproveAgent`, `TransferInternal`, `Withdraw`, private websocket.

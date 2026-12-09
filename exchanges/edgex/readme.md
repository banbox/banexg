# edgeX (V2)

USDC-margined perpetual DEX, including stock and FX perps. `bex.New("edgex", opts)`.

```go
exg, err := bex.New("edgex", map[string]interface{}{
    banexg.OptApiKey:    "...",
    banexg.OptApiSecret: "...",
    banexg.OptPassword:  "...",                // API passphrase
    banexg.OptUID:       "543429922991899150", // numeric account id
    "SignerKey":         "0x...",              // L2 signer key, only for placing orders
})
```

## Credentials

Create them under API Management (Perps V2): key, secret, passphrase, account id, and the SDK Signer private key (`SignerKey`, per account entry or top level). Public data needs none. **No testnet is documented: orders are real**; `NoTrade: true` blocks order endpoints.

## Features

- Symbols `BASE/USDC:USDC`; `Market.Asset` is `stock`/`forex` for those perps.
- Market data, order book (15/200 levels), OHLCV, funding.
- Balance, positions, account access, create/cancel/query orders, my trades.
- Websocket: order books, trades, klines, my trades, positions (size and entry value only).
- Not supported: trigger orders, order edit, leverage setting, balance stream, withdrawals/transfers.

## Order notes

- Types: `market`, `limit`.
- `clientOrderId`, `postOnly`, `reduceOnly`, `timeInForce` GTC/IOC/FOK/PO, `goodTillDate` (expiry, default 22 days).
- Market orders are IOC with a very wide signed protection price (buy: 10x oracle).
- `FetchTickers` costs one request per symbol and tickers have no bid/ask.

## Verification

Signing matches the official SDK vectors. Live tests are read-only (public data, auth error, public streams). **No order or private stream has been verified**; rate limits are conservative guesses.

# GRVT

Perpetual DEX. `bex.New("grvt", opts)`. Docs: https://api-docs.grvt.io

## Credentials

- `ApiKey`: API key (used to log in; the session renews itself).
- `ApiSecret`: private key that signs orders (the address authorized for the API key).
- `UID`: trading sub account id.
- `Env: "test"`: testnet. `NoTrade: true` blocks order calls.

## Markets and features

- Perpetuals only, `BTC/USDT:USDT` (`BTC_USDT_Perp`); equity perps have `Asset=stock`, commodity perps `Asset=cfd`.
- Market data (one request per symbol for tickers), order book (10/50/100/500), OHLCV, funding.
- Balance, positions, account access, orders, my trades, create and cancel.
- Websocket: order books (500ms), trades, klines, my trades, positions. One candle interval and one book depth per instrument per connection.
- Not supported: order edit, trigger/TP-SL orders, leverage/margin mode, income history, order/balance/mark price streams, spot, options, dated futures.
- Fees (taker 0.045%, maker 0) are assumed defaults.

## Order notes

- Types: `market`, `limit`; `timeInForce` GTC/IOC/FOK/PO, `postOnly`, `reduceOnly`.
- `clientOrderId`: unsigned 64-bit integer (random in [2^63, 2^64) if absent).
- `CreateOrder` returns an order keyed by its client id; cancel/fetch accept either id (`0x...` = order id, decimal = client id).
- Orders expire with their signature after 29 days.

## Verification

- Testnet public REST and websocket: verified (2026-12-08).
- **Nothing private is verified**: the supplied testnet credentials were rejected at login.
- Private tests: set `GRVT_TEST_ACCID`, `GRVT_TEST_KEY`, `GRVT_TEST_SECRET` (testnet only).

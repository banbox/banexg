# Bybit

`bex.New("bybit", opts)` (V5 API). Markets: spot, USDT/USDC (linear) and coin-margined (inverse) contracts, options. Spot, linear and inverse load by default; add `option` to `CareMarkets` for options.

## Features

- Market data: tickers, OHLCV (`priceType` mark/index etc. on contracts; options only mark; spot has no price series), order book, funding rate and history, derivatives metrics (linear/inverse swaps), option greeks (pass `symbols` or `baseCoin`; no rho). WebSocket: order books, trades, klines, mark prices.
- Account and trading: balance (unified account by default; override with param `accountType`), positions, create/edit/cancel/query orders, my trades, income history, leverage and risk tiers, margin mode, account access. WebSocket: my trades, balance, positions, account config.
- No leverage setting or brackets for options.

## Credentials

`ApiKey` and `ApiSecret`, created under API Management (system-generated HMAC key). Public data needs none.

## Environments

- `Env: "test"`: testnet.
- `Env: "demo"`: demo trading (own REST and private stream; market data comes from mainnet; use a demo key).
- `Site`: regional site `tr`, `kz`, `ge`, `id`, `ae`, `eu`, `jp`, `hk` (`ae`/`eu` have no websocket host; `jp`/`hk` have no testnet stream).

## Options and params

- Option `RecvWindow`: ms a signed request stays valid, default 30000.
- `CreateOrder`: `triggerBy` (`last`/`mark`/`index`, contracts), `selfTradePrevention` (`CancelMaker`, `CancelTaker`, `CancelBoth`), `marginMode` (spot: any value borrows on margin), `positionIdx` (0 one-way, 1 hedge long, 2 hedge short; default derived from `positionSide`), `brokerId`. Other native V5 fields (`tpslMode`, `tpLimitPrice`, `slLimitPrice`, `mmp`, `orderIv`, ...) pass through where the market allows them.
- `FetchOrders`: `until`, `cursor` (resume from `nextPageCursor`), `loopIntv` (walk the range in windows, at most 7 days), `autoClip`, `direction`. A `before` cursor is rejected.
- `FetchCurrencies`: `currency`.

## Order notes

- Types: `market`, `limit`, `stop_market`, `stop_limit`, `take_profit_market`, `take_profit_limit`, `trailing_stop_market`.
- `stop_*` / `take_profit_*` create conditional orders from `triggerPrice` (or the matching `stopLossPrice`/`takeProfitPrice`). On opening `market`/`limit` orders, `stopLossPrice`/`takeProfitPrice` are attached TP/SL (spot: `limit` only). On a closing contract order (`reduceOnly`, or the hedge side being reduced) a single one of them makes the order itself conditional. `triggerDirection` is derived for contracts unless given.
- Options take no trigger price or conditional type, and have no kline stream.
- `trailing_stop_market` is contracts only: it sets the position's trading stop, needs `trailingDistance` (optional `activationPrice`; no `callbackRate`) and returns an order without an id.
- `reduceOnly` and `positionSide` are contract only; `cost` is spot only. `closePosition` is contract only.
- Option orders need a `clientOrderId`.
- The old keys `trailingDelta` and `selfTradePreventionMode` are rejected: use `trailingDistance`, `selfTradePrevention`.

## Verification

- Live: public endpoints only (markets, tickers, OHLCV, option greeks); `BANEXG_LIVE=1 go test ./exchanges/bybit -run TestLive -v`.
- Not verified live: any private REST or websocket feature, testnet and demo trading.

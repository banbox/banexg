# Deribit

`bex.New("deribit", opts)`. Markets: spot, inverse and linear (USDC) perpetuals and futures, options; all load by default. Combos are not loaded.

## Symbols
| id | symbol |
|---|---|
| `BTC-PERPETUAL` | `BTC/USD:BTC` |
| `BTC_USDC-PERPETUAL` | `BTC/USDC:USDC` |
| `BTC-25DEC26` | `BTC/USD:BTC-261225` |
| `BTC-29JAN27-105000-C` | `BTC/USD:BTC-270129-105000-C` |
| `AVAX_USDC-8DEC26-4d8-C` | `AVAX/USDC:USDC-261208-4.8-C` |
| `BTC_USDC` | `BTC/USDC` (spot) |

## Units (important)
`ContractSize` is 1 everywhere; amounts are what the API takes:
- inverse perpetuals/futures: **USD** (BTC step 10, ETH step 1);
- linear and options: base / underlying coin. Coin-margined option prices are quoted in the coin.
- Some options/futures have a price tick that grows with price; order prices are rounded accordingly.
- `Cost` of inverse futures is the USD amount; an option `Cost` is the premium.
- Order objects carry no fee: `FetchOrder` with `ParamCompleteOrder` sums it from the order's fills (not verified against a real account). `user.trades` and my trades carry fees.

## Features
- Tickers (option tickers keep greeks/IV in `Info`), `FetchGreeks`, OHLCV (1m 3m 5m 10m 15m 30m 1h 2h 3h 6h 12h 1d), order book, funding.
- Balance, positions, create/edit/cancel/query orders, my trades (`FetchOrders` and `FetchMyTrades` need a symbol).
- Websocket: order books, trades, klines, mark price, my trades, balance (one currency per push; param `currency` to pick one).
- Not supported: leverage management (Deribit has none per instrument), order or position stream, income history, combos, block trades, trigger-order edit, cancel all / by label.

## Credentials and testnet
`ApiKey` = **Client ID**, `ApiSecret` = **Client Secret** of a Deribit API key (scopes `account:read`, `trade:read_write`). `Env: "test"` uses test.deribit.com (separate account and key).

## Order notes
- Types: `market`, `limit`, `stop_market`, `stop_limit`, `take_profit_market`, `take_profit_limit`.
- `triggerPrice`/`stopLossPrice`/`takeProfitPrice`; `triggerBy`: `last` (default), `mark`, `index`.
- `clientOrderId` is sent as the order label (max 64 chars; duplicates are accepted).
- `postOnly`, `reduceOnly`, `timeInForce` GTC/IOC/FOK/GTD (GTD = good till the trading day ends). `postOnly` is rejected on spot.
- Other Deribit params pass through.
- Recent history only covers orders 30 min / trades 24 h; an older `since` also reads the historical set, which lags slightly.
- Spot tickers have no quote volume.

## Verification
- Public REST/ws: production and testnet.
- Private REST/ws on testnet with a real key (before the latest order-param refactor): balance, positions, order lifecycle, IOC/FOK/post-only, reduce-only, stop/take orders, options, dated futures, spot, greeks, history paging, error mapping, websocket re-authentication.
- Not verified: production trading.
- Testnet quirks: `BTC_USDC` spot is routed elsewhere (use `BTC/USDT`); order calls may answer rate-throttle or `connection_not_ready`.
- Run: `BANEXG_LIVE=1 DERIBIT_TEST_ID=... DERIBIT_TEST_SECRET=... go test -run TestLivePriv ./exchanges/deribit/`.

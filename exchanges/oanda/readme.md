# oanda

OANDA v20: forex / metals / CFDs, 24x5. Registered name `oanda`.

## Credentials
- `ApiKey` = personal access token (create it in the OANDA account portal), `UID` = account id (e.g. `101-001-1234567-001`). Without `UID` the account is discovered via `GET /v3/accounts` when exactly one exists (otherwise set it).
- `Env: "test"` selects the fxTrade Practice hosts (`api-fxpractice` / `stream-fxpractice`).
- OANDA serves no data without a token, including instruments and prices.

## Symbols
`EUR_USD` <-> `EUR/USD`, `spot`, asset `forex` or `cfd` (metals and CFDs); amounts are base units; margin rate (`MarginRate`, `MarginSpec.InitLong/InitShort`, source `account`) and pip size are filled; `Rules.ShortSell` is yes (signed units). The instrument list depends on the account.

## Features
Supported: tickers (bid/ask, last = mid), OHLCV (`5s 10s 15s 30s 1m 2m 4m 5m 10m 15m 30m 1h 2h 3h 4h 6h 8h 12h 1d 1w 1M`), order book (pricing ladder, not a full book), balance, positions, create / edit / cancel / query orders, income history, fill history, swap rates, order book / own trade / balance streams.

Not supported: trading calendar (no endpoint), setting leverage (account level), trade, candle and mark price streams.

## Details
- Candles: `params["priceType"]` = `mid` (default) / `bid` / `ask`. Volume is the tick count. The last candle may be unfinished. Max 5000 per request.
- Order types: `market` (`timeInForce` FOK default or IOC), `limit`, `stop_market` (price or `triggerPrice`), `market_if_touched`; with `positionId` (trade id) `take_profit_market`, `stop_market` (= that trade's stop loss) and `trailing_stop_market` (`trailingDistance`). `stop_limit` is not available.
- Entry orders take `stopLossPrice`, `takeProfitPrice`, `trailingDistance` as on-fill orders. Params: `positionFill` (OPEN_ONLY, REDUCE_FIRST, REDUCE_ONLY, DEFAULT; `reduceOnly` = REDUCE_ONLY), `priceBound`, `triggerBy` bid/ask/mid or native `triggerCondition`, `clientOrderId`, `tag`, `comment`, `goodTillDate`. Post-only is refused.
- EditOrder replaces the order; OANDA assigns a new id, which is returned. Cancel/Fetch accept `clientOrderId` in params (sent as `@id`).
- Order fills: OANDA orders carry no filled amount; a FILLED order is filled completely and average price/commission come from its fill transaction.
- Netting vs hedging: one `Position` per non-empty side (long/short) per instrument.
- Balance: Total = NAV, Used = marginUsed, Free = marginAvailable, UPol = unrealizedPL, Equity = NAV, Margin = marginUsed, MarginFree = marginAvailable, in the account currency.
- Income: ORDER_FILL pl (`pnl`) and commission (`commission`, negative), DAILY_FINANCING per instrument (`financing`), TRANSFER_FUNDS (`transfer`).
- Swap rates: OANDA long/short financing rates as published per instrument (annual, signed from the account point of view).
- A 5xx on an order call is `CodeExecutionUnknown` and is never retried.

## Streams
Heartbeats, idle timeouts and reconnects are handled; after a reconnect missed fills are caught up. Changing the watched instruments reconnects the price stream. OANDA allows 20 streams per IP.

## Verification
Offline tests only, with fixtures modeled on official doc samples; nothing is recorded as verified against a real account. `BANEXG_LIVE=1 OANDA_TOKEN=... go test ./exchanges/oanda` (practice token, optional `OANDA_ACCOUNT`) only reads.

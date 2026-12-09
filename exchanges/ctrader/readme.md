# ctrader

cTrader Open API: forex / CFD brokers on cTrader. Registered name `ctrader`. Rate limits are paced (about 40 req/s,
4.5 req/s historical).

## Credentials

| option | meaning |
|---|---|
| `ApiKey` | application Client ID |
| `ApiSecret` | application Client Secret |
| `Token` | access token |
| `UID` | ctidTraderAccountId (optional: discovered from the token; `Env: test` picks demo accounts) |
| `RefreshToken` | optional, enables auto refresh (also a per-account credential key) |
| `OnToken` | `banexg.FuncOnToken`, called after each refresh: persist the new pair (refresh tokens rotate) |
| `Env` | `test` = demo host, otherwise live |

On an unauthorized answer the token is refreshed once and the call retried.

### Obtaining the tokens (done by you, outside the adapter)
1. Register an app at https://openapi.ctrader.com/apps; note Client ID / Secret and set a redirect URI.
2. Open `https://id.ctrader.com/my/settings/openapi/grantingaccess/?client_id=<ID>&redirect_uri=<URI>&scope=trading&product=web` (scope `accounts` for read only), log in, grant accounts.
3. Take `code` from the redirect and exchange: `GET https://openapi.ctrader.com/apps/token?grant_type=authorization_code&code=<code>&redirect_uri=<URI>&client_id=<ID>&client_secret=<SECRET>` -> `accessToken`, `refreshToken`, `expiresIn`. The Playground on the apps page gives the same pair.
4. Refresh: `GET .../apps/token?grant_type=refresh_token&refresh_token=<RT>&client_id=<ID>&client_secret=<SECRET>` (done automatically).

## Markets

Symbol `BASE/QUOTE` (on a clash the later one is `BASE/QUOTE#<symbolName>`), `Market.ID` = symbolId, type `spot`, asset
`forex` or `cfd`. Amount is in base units. Close-only symbols have status close-only; disabled ones are inactive.
Weekly trading sessions and the symbol's time zone are filled; `Info` keeps lot size, swaps, schedule and holidays.
Timeframes: `1m 2m 3m 4m 5m 10m 15m 30m 1h 4h 12h 1d 1w 1M`.

## Features

- Data: tickers, order book (top of book; the stream adds depth when asked), OHLCV, order book and OHLCV streams, swap
  rates (annual fraction), trading calendar (weekly schedule minus holidays).
- Account: balance (equity includes unrealized P&L), positions (hedged accounts: one per `Position.ID`), orders, deals,
  own trade / balance / position streams.
- Trading: create, edit (pending orders: volume, price, trigger, SL/TP), cancel.

## Order mapping

| CreateOrder | cTrader |
|---|---|
| `market` | MARKET |
| `market` + `price` + `slippage` (ratio) or `slippageInPoints` | MARKET_RANGE (base price = price) |
| `limit` | LIMIT |
| `stop_market` (`triggerPrice` or price) | STOP |
| `stop_limit` (`triggerPrice` + `price`) | STOP_LIMIT; the limit is sent as a distance beyond the stop (a limit on the other side is refused) |
| `stopLossPrice` / `takeProfitPrice` | attached to limit/stop orders; for market orders set on the position after the fill (if that fails you get the filled order and the error) |
| `trailing: true` + `stopLossPrice` | trailing stop loss (old `trailingStop` is rejected) |
| `market` + `positionId` | close that position, partial when amount < volume, amount <= 0 closes all |
| `market` + `reduceOnly`, no `positionId` | closes opposite positions oldest first |
| `limit`/`stop_limit` + `positionId` | pending order attached to the position |
| `stop_market` / `take_profit_market` + `positionId` | sets the position's stop loss / take profit level (the other is kept) |

`timeInForce`: GTC, IOC, FOK, GTD (`goodTillDate`), MOO; market orders take IOC, FOK or MOO. Post-only and trailing order
types are refused. `triggerBy` bid/ask or `stopTriggerMethod` (TRADE, OPPOSITE, DOUBLE_TRADE, DOUBLE_OPPOSITE) selects the
trigger quote. Also `clientOrderId`, `tag` (label), `comment`. A timeout on a trading request is `CodeExecutionUnknown`.

## Verification

Only public requests were run live against the demo proxy (version, auth error mapping). All private and trading paths are
covered by a fake-server test only. Netted accounts are handled as one position per symbol but untested.
Live tests: `BANEXG_LIVE=1 go test -run Live ./exchanges/ctrader/` (account test needs `CTRADER_CLIENT_ID`,
`CTRADER_CLIENT_SECRET`, `CTRADER_TOKEN`, optional `CTRADER_ACCOUNT`, `CTRADER_REFRESH`).

# longbridge

Longbridge OpenAPI: HK / US stock trading, plus A-share and SG quotes. Registered name `longbridge`.

## Features
Supported: tickers, OHLCV, order book, create / edit / cancel / query orders, balance, positions, fill history, trading
calendar, order book / trade / own trade streams. Symbols load lazily (no list-all endpoint).

Not supported: candlestick push, Longbridge US-region accounts, margin/short-selling details, tick size tables, ETF vs
stock distinction, corporate actions.

## Credentials and options
| Option | Meaning |
|---|---|
| `ApiKey` | app key (legacy) or OAuth client_id |
| `Token` | access token |
| `ApiSecret` | app secret, legacy mode only; empty means OAuth |
| `RefreshToken` | OAuth refresh token (also a per-account credential key) |
| `OnToken` | `banexg.FuncOnToken`, called after each refresh: persist the rotated tokens |
| `Symbols` | standard symbols preloaded by LoadMarkets |
| `Site` | `cn` for the mainland China endpoints |

First token: OAuth (recommended) means registering an OAuth client in the developer centre and completing the
authorization code flow once; legacy means creating an App Key/Secret and access token there.
Refresh is automatic (OAuth 1h before expiry, legacy 7 days before, and once after a 401003). Refreshed tokens live in
memory only.

There is no sandbox host, so `Env: "test"` is rejected. Paper trading is decided by the credentials of the account:
check which account the token belongs to before trading.

## Symbols
Standard `0700.HK` <-> Longbridge `700.HK` (HK codes padded to 4 digits); `AAPL.US`, `600519.SH`, `000001.SZ`
unchanged. `BRK.B.US` splits at the last dot. `ExgReal` is the MIC (XHKG, XNAS, XNYS, XSHG, XSHE); indexes have none and carry the market's MIC in `Market.Calendar`.
Longbridge has no list-all endpoint: other symbols load on first use.

## Orders
- Types: `limit` (LO) and `market` (MO). Everything else, including stops, needs `params["orderType"]`: ELO, AO, ALO,
  SLO, ODD (HK only), LIT, MIT, TSLPAMT, TSLPPCT. Odd lots need `ODD`; other non-US amounts must be a lot multiple.
- `triggerPrice` only with `orderType` LIT or MIT. `trailingDistance` (amount) for TSLPAMT, `callbackRate` (percent) for
  TSLPPCT. Also `limitOffset`, `monitorPrice`, `triggerCount`, `limitDepthLevel`, `comment` (old `remark` is rejected),
  `clientOrderId`.
- `session` (US): `""` regular, `ext` any time, `night` overnight; `all` is rejected.
- `timeInForce` `DAY` (default), `GTC`, `GTD` (+ `goodTillDate` UTC ms, taken as a date in the market time zone; alone it
  implies GTD).
- `postOnly`, `reduceOnly`, `IOC`, `FOK` are refused.

## Known limits
- Timeframes: `1m 2m 3m 5m 10m 15m 20m 30m 45m 1h 2h 3h 4h 1d 1w 1M 3M 1y`.
- `params["adjust"]`: none and `AdjPre` only.
- Rate limits: trading 30 calls/30s, history candles 60/30s.
- `FetchOrders`: more than 1000 history rows in the window is an error; narrow since/until.
- Depth push: HK LV1 has one level unless the account has LV2.

## Data notes
- Amounts are shares (`Precision.Amount` 1). The board lot is `Market.Stock.LotSize`, also `Limits.Amount.Min` and, unless the exchange rules say otherwise (STAR), `Rules.MinBuyQty/BuyQtyStep`. `Ticker.Status` reports halted / suspended.
- Balance: `Equity` = net assets and `BuyingPower` are account level, on the account currency's entry.
- Position `Frozen` = quantity - available quantity.
- A full stream channel drops the oldest item.

## Verification
No credentials were available: no private endpoint or websocket flow has been run live, only offline tests (signature
vector, response samples, local fake gateway).

## Calendar

`FetchCalendar(market, ...)`: `market` is a symbol, a MIC or `HK`/`US`/`CN`/`SG`; unknown values are
`CodeUnsupportMarket`. Bounds are inclusive dates of the market's zone; days are ascending and unique. Sessions are
the daily template (pre-market, regular, after-hours). The US overnight session is not listed: the source does not
say on which nights it opens. Half days (`HalfDay`) drop the HK afternoon session; the early close time of other
markets is not in the source. `FetchCalendarSpan`: the most recent year of past days (older dates are left out), no
documented limit ahead. `Stock.Board` is set for A-shares.

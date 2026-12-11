# zerodha

Zerodha Kite Connect v3: NSE / BSE stocks and NFO / BFO futures and options (REST + WebSocket).
Official docs: <https://kite.trade/docs/connect/v3/>. No sandbox exists (`Env: "test"` does not work).

## Credentials

| Option | Meaning |
|---|---|
| `ApiKey` | Kite `api_key` |
| `ApiSecret` | `api_secret`, only needed by `GenerateSession` |
| `Token` | access token of the day |

Create a Kite Connect app at kite.trade to get the key pair.

The login is manual and the token expires at 06:00 IST of the next day:

1. `exg.LoginURL(nil)` (methods of `*zerodha.Zerodha`) -> open it, log in; the redirect URL carries `request_token`.
2. `exg.GenerateSession(requestToken, nil)` exchanges it and keeps the token for the account; or set `Token` / call `SetAccessToken(token, nil)` with a token
   obtained elsewhere. Orders need a static IP registered for the app (Zerodha rule, not checked here).

## Markets and symbols

Markets come from the public instruments dump (`GET /instruments/{exchange}`, no credentials). `CareMarkets` selects what
is downloaded: `spot` (NSE + BSE, default), `linear` / `option` (NFO + BFO). The dump is huge (70k rows), so derivatives are opt in.

| Kind | Symbol | Market.ID | ExgReal |
|---|---|---|---|
| NSE stock | `RELIANCE.NS`, `M&M.NS`, `CENTRALBK-BE.NS` | `NSE:RELIANCE` | `XNSE` |
| BSE stock | `RELIANCE.BO` | `BSE:RELIANCE` | `XBOM` |
| Index (quotes and candles only, `Active=false`) | `NIFTY 50.NS` | `NSE:NIFTY 50` | `XNSE` |
| NFO / BFO future | `NIFTY/INR:INR-261229` | `NFO:NIFTY26DECFUT` | `XNSE` / `XBOM` |
| option | `NIFTY/INR:INR-261229-25900-C` (`-P`) | `NFO:NIFTY26D0825900CE` | `XNSE` / `XBOM` |

`Market.ID` is Kite's `EXCHANGE:TRADINGSYMBOL` key. Futures and options carry `Market.Product` (the underlying root, e.g. `NIFTY`). Stocks: amount in shares (`Precision.Amount` 1); a series with `lot_size` above 1 has it in `Stock.LotSize` and `Limits.Amount.Min`, and orders that are not whole lots are rejected. Futures and options: amount in **lots**
(`ContractSize` = lot size); order quantities, positions, depth and volumes are converted. `Order.Cost` is
`filled x average` (multiply by `ContractSize` for the notional). Prices are rounded to the tick size. Session
09:15-15:30 IST; there is no holiday calendar. ETFs are reported as `stock`. CDS, MCX and NCO are not loaded.

## Features

- Tickers, order book (5 levels), OHLCV (`1m 3m 5m 10m 15m 30m 60m 1h 1d`, raw prices only, `until` param), balance
  (INR), positions (with param `holdings=true` the demat holdings), create / edit / cancel / query orders
  (`FetchOrders` / `FetchOpenOrders` cover the current trading day only, an API limit).
- Streams: order book and own trades (derived from order postbacks); one connection, max 3000 instruments.
- Not available: trade, candle, balance and position streams, trading calendar, corporate actions.

## Orders

| Item | Mapping |
|---|---|
| type | `limit`, `market`, `stop_limit` (SL, needs `triggerPrice`), `stop_market` (SL-M); no take profit types |
| `timeInForce` | `DAY` (default), `IOC`, `TTL` (+ `validityTtl` minutes); GTC, FOK are refused |
| `clientOrderId` | sent as `tag` (1-20 alphanumeric) |
| `slippage` | ratio (0.01 = 1%): market protection of `market` and `stop_market` orders |
| `marketProtection` | native form: `-1` automatic (default), 1-100 percent, `0` none |
| `product` | `CNC` (default stocks), `NRML` (default F&O), `MIS`, `MTF` |
| `variety` | `regular` (default), `amo`, `co`, `iceberg` (+ `icebergLegs` 2-50, `icebergQuantity`), `auction` (+ `auctionNumber`) |
| others | `disclosedQuantity`, `autoslice`; `postOnly` / `reduceOnly` are refused |

`triggerPrice` on a market/limit order is accepted only for cover orders (`variety=co`).
`EditOrder`: `amount` is the new total quantity (<=0 keeps it), `price` <=0 keeps it. `CancelOrder` finds the variety
itself (or pass `variety`); `parentOrderId` for the second leg of cover orders.
A `NetworkException`, `DataException` or 5xx on a trading call is `CodeExecutionUnknown`: query orders before retrying.
Orders require a static IP registered for the app (Zerodha rule, not checked locally).

## Limits

10 requests/s, quote 1/s, historical 3/s. Order quotas (400/min, 5000/day, 25 modifications per order) are counted
locally per process and refused with `CodeRateLimit`. Candle span per request (60 days for 1m ... 2000 days for 1d)
follows Kite's published limits. No historical data of expired contracts.

## Verification

Live without valid keys only: the public instruments dump loads and a bogus key is refused
(`BANEXG_LIVE=1 go test ./exchanges/zerodha -run Live`). Account, trading, quotes and streams are tested against stubs
and the official SDK test data, never against a real account.

# Kraken

`bex.New("kraken", opts)` covers two independent Kraken systems chosen by market type: `spot` (default) and `linear` (Kraken Futures flexible contracts: `PF_` perpetuals and `FF_` dated). Select futures with option `MarketType: "linear"` or param `market`. Legacy inverse futures and options are not available.

## Symbols

| symbol | id |
|---|---|
| `BTC/USD` | `XXBTZUSD` (`altname`/`wsname` also resolve) |
| `BTC/USD:USD` | `PF_XBTUSD` |
| `BTC/USD:USD-261225` | `FF_XBTUSD_261225` |

Legacy asset codes are standardized (`XBT`→`BTC`, `XDG`→`DOGE`, `ZUSD`→`USD`). Sub-balances (`.S`, `.M`, `.F`, ...) are summed into the base asset. Dark-pool pairs are skipped.

## Credentials

Spot and Futures use **different API keys**:

- `ApiKey` / `ApiSecret`: spot key (needs query funds, create/modify orders, WebSocket permissions as used).
- `FuturesApiKey` / `FuturesApiSecret`: futures key, top level or per account entry in `Creds`.

A missing pair only fails the calls that need it. `Env: "test"` selects the futures demo (demo keys); **spot has no sandbox** and its calls fail with `CodeSandboxNotSupport`.

## Features

- Public: markets, tickers, OHLCV (spot: newest 720 only; futures: `priceType` = `mark`/`index`), order book, funding rates and history.
- Private: balance, create/edit/cancel/query orders; futures only: positions, my trades, leverage and brackets.
- WebSocket: order books, trades; spot klines; futures mark price; my trades and balance (both); positions (futures).
- Not supported: income history, `SetMarginMode`, spot trade history (`FetchMyTrades` is futures only), futures order history (`FetchOrders` on linear), account config watcher, spot margin, FOK.

## Orders

- Types: `market`, `limit`, `stop_market`, `stop_limit`, `take_profit_market`, `take_profit_limit`; one trigger per order (`triggerPrice`, `stopLossPrice`, `takeProfitPrice`).
- `timeInForce` GTC/IOC, `postOnly`, `reduceOnly`, `clientOrderId`.
- `cost`: spot market buy sized in quote currency.
- `triggerBy`: futures trigger source `last` (default), `mark`, `index` (replaces `triggerSignal`).
- Futures trigger orders take no `postOnly` or IOC.
- Futures `FetchOrder` only knows open orders and those finished in the last 5 seconds. Spot `FetchOrders` reads at most 1000 closed orders.
- `SetLeverage` param `marginMode` (`cross`/`isolated`; keeps the configured mode when omitted) is the only way to change margin mode.

## Limitations

- Futures `FetchMyTrades` reports no fee over REST; fills sharing a millisecond across pages may be missed.
- REST futures positions carry no mark price or margin; pushed positions always say `cross`.
- Maintenance margin tiering is an assumption, not stated by Kraken docs.
- Kraken's counter-based rate limits are not modelled (fixed request spacing).
- Spot ticker `Open`/`Percentage` use today's open; high/low/volume are rolling 24h.
- The futures websocket is the v1 API, which Kraken announces as unavailable from 2027-03-01.

## Verification

Public market data was smoke tested live. No private spot or futures REST/websocket feature was run with a real key; the futures challenge signature has no official test vector.

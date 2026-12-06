# gate

Gate (gate.io) APIv4 adapter implementing `banexg.BanExchange`: spot (`/spot/*`), USDT-settled perpetuals
(`/futures/usdt/*`, market type `linear`) and BTC-settled inverse perpetuals (`/futures/btc/*`, `inverse`).

```go
exg, err := gate.New(map[string]interface{}{
    banexg.OptApiKey: "...", banexg.OptApiSecret: "...",
    // banexg.OptMarketType: banexg.MarketLinear,
    // banexg.OptEnv: "test",   // Gate testnet (REST + spot/usdt ws; the btc futures ws is not served there)
})
```

Symbols: `BTC/USDT` (spot), `BTC/USDT:USDT` (linear), `BTC/USD:BTC` (inverse).

## Semantics

- Signing: HMAC-SHA512 over `method\n/api/v4/path\nquery\nsha512hex(body)\ntimestamp(s)`, headers `KEY`/`SIGN`/`Timestamp`.
- Amounts are always base-asset amounts. Linear futures are integer contracts on the wire, converted with
  `quanto_multiplier` (`Market.ContractSize`). Inverse contracts have no base multiplier: amounts are contract counts
  (`ContractSize = 1`). Precision and limits are expressed in the same units. `enable_decimal` contracts accept
  fractional contract sizes (step `order_size_min`), sent as decimal strings.
- Market orders are sent as `price=0` with `tif=ioc`. Spot market buys are sized in quote currency: pass `cost`
  or a price so the quote amount can be derived.
- Futures sign (negative = short) is derived from the side. In dual (hedge) mode `reduce_only` is inferred from
  `positionSide` (buy+short or sell+long closes).
- Take-profit/stop-loss/trigger orders use Gate price-triggered endpoints; their ids are prefixed `algo:`
  (use the same id for `CancelOrder`/`FetchOrder`). Futures trigger orders are always reduce-only.
- Client order ids are normalized to `t-<=28 chars [0-9A-Za-z_.-]>`; `BuildClientOrderID`/`ParseClientOrderID` are provided.
- Errors: HTTP 4xx `{label,message}` are mapped to neutral `errs` codes; 429 is rate limit; 5xx on a trading
  request is `ExecutionUnknown` (never retried).
- Leverage brackets come from `risk_limit_tiers`; maintenance margin = rate * notional - deduction.
- `SetMarginMode` implements `banexg.MarginModeSetter` (futures).
- `FetchMyTrades` implements `banexg.MyTradesFetcher`: `/spot/my_trades` (page paging) and `/futures/{settle}/my_trades`
  (`my_trades_timerange` when since/`until` is given; offset paging); symbol optional, ascending result. Fills are
  private, so there is no live test. Spot/futures order listings page past 100 rows up to `limit`; spot `ws` balance
  pushes of unified accounts trigger a `FetchBalance` refetch.

## Pass-through params (`params map[string]interface{}`)

| key | where | meaning |
|---|---|---|
| `account` | all | account name |
| `market` | all | `spot`/`linear`/`inverse` when no symbol is given |
| `clientOrderId` | create | client id, becomes Gate `text` |
| `timeInForce`, `postOnly` | create | `GTC`/`IOC`/`FOK`, post-only (`poc`) |
| `reduceOnly`, `closePosition` | create/trigger | reduce-only; close the whole position |
| `positionSide` | create/positions | `long`/`short` (dual mode) |
| `triggerPrice`, `takeProfitPrice`, `stopLossPrice` | create | price-triggered orders |
| `expiration` | trigger create | trigger order lifetime in seconds (default 2592000) |
| `acctType` | spot create/query/balance | Gate spot `account` field (`spot`/`margin`/`cross_margin`/`unified`); defaults to `unified` for unified accounts (detected once via `/account/detail`), whose spot balance is read from `/unified/accounts` |
| `cost` | spot market buy | quote amount |
| `marginMode` | SetMarginMode | `isolated`/`cross` |
| `algoOrder` | order queries | target price-triggered orders |
| `fullSnapshot` | open orders | fail instead of returning partial pages |
| `price` | FetchOHLCV | `mark` or `index` klines (futures) |
| `until` | history queries | end time ms |
| any other key | create/query | passed to Gate as-is (`stp_act`, `status`, `page`, `limit`, ...) |

## WebSocket (v4)

Public: `order_book` (top-N snapshots), `trades`, `candlesticks`, `tickers` (mark price, futures only).
Private (signed): `orders` (-> `WatchMyTrades`, per-fill deltas derived from cumulative fills), `balances`, `positions`
(-> `WatchPositions`, `WatchAccountConfig`). Futures private channels need the user id; it is fetched once from
`/account/detail`. One call may only mix symbols of a single market type.

## Known gaps

- Futures `WatchMyTrades` carries no fee (order pushes do not report it); spot fee is a cumulative delta.
- Futures `balances` pushes trigger a REST refresh rather than being parsed directly.
- BTC futures testnet websocket is not served by Gate.
- Private endpoints and private websocket channels are verified against stubs and documentation only, not against live accounts.

## Tests

`go test ./gate` is offline. Live public smoke tests: `BANEXG_LIVE=1 go test ./gate -run TestLive -v`.

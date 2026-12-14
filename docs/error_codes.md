# Exchange-Neutral Error Codes

`errs.Error.Code` is the public error contract. Exchange-native numeric/string
codes are not exposed. Codes are `iota` values defined in `errs/data.go`: compare
the constants, never persist or hard-code the numbers.

Request and capability errors:

| Code | Meaning |
| --- | --- |
| `CodeNotSupport` | Method, API, order type or valid-but-unsupported option |
| `CodeParamRequired` / `CodeParamInvalid` | Missing parameter / invalid value or renamed key |
| `CodeUnsupportMarket` | Market type not supported |
| `CodeInvalidTimeFrame` | Timeframe not supported |
| `CodeCredsRequired` / `CodeAccKeyError` | Missing credentials / bad key or account selector |
| `CodeNoTrade` | Trading call on a `NoTrade` account |
| `CodeSandboxNotSupport` | Not available in this environment |

Trading semantics:

| Code | Meaning |
| --- | --- |
| `CodeRateLimit` | Request quota exceeded |
| `CodeTemporarilyBanned` | Temporary client/IP ban |
| `CodeExecutionUnknown` | The exchange did not confirm whether a trading request executed |
| `CodeExchangeError` | Unclassified exchange rejection |
| `CodeSymbolInvalid` | Unknown or invalid instrument |
| `CodeMarketUnavailable` | Instrument is closed, delisted, or unavailable |
| `CodeOrderNotFound` | Order does not exist |
| `CodeOrderRejected` | Order rejected without a more specific category |
| `CodeInsufficientFunds` | Wallet/available balance is insufficient |
| `CodeInsufficientMargin` | Position/order margin is insufficient |
| `CodeRiskLimit` | Position, order, leverage, or risk-tier limit exceeded |
| `CodePositionModeConflict` | Position/margin mode conflicts with the operation |
| `CodeReduceOnlyRejected` | Reduce-only constraints reject the order |
| `CodeDuplicateRequest` | Duplicate request or client order ID |
| `CodeNoChange` | Requested state is already active |
| `CodeAccountRestricted` | Trading/account/region/compliance restriction |
| `CodeStreamExpired` | User stream token is absent or expired |
| `CodeOrderWouldTrigger` | Trigger order would execute immediately |
| `CodeOrderNotCancelable` | Order is final or cannot be canceled |
| `CodeLeverageInvalid` | Leverage cannot be changed in the current account mode |
| `CodePrecisionViolation` | Amount/price precision or step is invalid |

## Mapping rules

Each adapter maps native errors in its own package (usually `exchanges/<name>/errors.go`;
bybit uses `common_util.go`), commonly with `banexg.ErrMap`: exact native codes first,
then message keywords; unknown codes map to `CodeExchangeError`.

HTTP 418/429 map to temporary ban/rate limit. For a risky (trading) request a
network failure, timeout, HTTP 408 or 5xx returns `CodeExecutionUnknown` and the
request is never re-sent, unless the adapter can prove from the response that it
did not execute. Reconcile order state before submitting again. Non-trading 5xx
responses map to `CodeServerError`.

Callers should compare only `err.Code`, for example:

```go
if err.Code == errs.CodeOrderNotFound {
	// Reconcile local order state.
}
```

## Order not found

Every adapter reports a missing order (fetch, cancel or edit of an id the venue does not know, including an empty
result for an order-scoped query and HTTP 404 of an order endpoint) as `CodeOrderNotFound`. `CodeDataNotFound` is
reserved for market data and catalog lookups (no quote, no funding rate, empty book, no account bound). Callers
reconciling orders compare `CodeOrderNotFound` only; `banexg.OrderNotFoundErr(err)` is the helper adapters use to
reclassify the generic not-found answer of an order endpoint.

## Market.Active and Market.Status

Every adapter sets `Market.Active` itself (tradable now). `Market.Status` is optional detail (`close_only`,
`suspended`, `delisting`, `risk`; empty is normal) and only some adapters fill it (ctrader, ig, kis, tushare, grvt).
When the catalog loads, `Active` is derived from `Status` in one place (`finishMarket`): a `suspended` market is never
`Active`; `close_only` (positions can still be closed), `delisting` (tradable consolidation period) and `risk` keep the
adapter's `Active`. Consumers should read `Active` for "can I trade it" and `Status` only for the reason.
`banexgtest.AssertMarketActive` is the shared assertion of the per-adapter `TestMarketsActiveStatus` tests (adapters
without a recorded catalog fixture - bitget, bybit, okx, longbridge - have none).

## Handling `CodeExecutionUnknown`

The venue may or may not have executed the request. The required handling:

1. Persist the order intent with its client order id **before** sending (`ParamClientOrderId`, or the id from
   `BuildClientOrderID`), so the id survives a crash.
2. Never resend the create request blindly, and do not change the id: the library does not retry a risky request and
   the caller must not either (set `ParamRetry: 0` on trading calls).
3. Reconcile by client order id: `FetchOrder(symbol, "", {ParamClientOrderId: id})` where the venue supports it
   (`FetchOrder by client id` below), otherwise `FetchOpenOrders` / `FetchOrders` / `FetchMyTrades` filtered by the
   id. Found: adopt the venue state. `CodeOrderNotFound` after the venue's visibility delay: only then is a new
   attempt safe, and only with a **new** client order id if the venue's repeat behavior is not `rejected` or
   `idempotent`.
4. A single writer per account owns the intent, the send and the reconciliation; two writers can each see "not
   found" and both resend.

What a venue does with a repeated client order id decides whether a resend with the same id is detectable:
`rejected` (error, no second order; usually `CodeDuplicateRequest`), `idempotent` (the original order is returned),
`duplicate` (a second order is created, so a resend is never safe), `none` (no client order id, reconcile by venue
order id only) and `unknown` (not documented or not verified for the adapter: treat a resend as unsafe). The adapters
declare the facts as `banexg.ClientOrderTraits` (`Reuse`, `LookupByClientID`) through the optional
`banexg.ClientOrderTraitsCapability`; `bex.ClientOrderTraitsOf(name)` reads them without creating an instance. The
table is generated from the declarations and checked by `bex.TestClientOrderTraitsDoc`
(`UPDATE_DOCS=1 go test ./bex -run TestClientOrderTraitsDoc` rewrites it). Each adapter's
`client_order_traits.go` cites the evidence.

<!-- client-order-traits:begin -->
| Venue | Repeated client order id | `FetchOrder` by client id |
| --- | --- | --- |
| alpaca | rejected | yes |
| aster | rejected | no |
| backpack | rejected | yes |
| binance | rejected | no |
| bingx | unknown | yes |
| bitget | rejected | yes |
| bybit | rejected | yes |
| coinbase | idempotent | no |
| cryptocom | rejected | yes |
| ctrader | unknown | no |
| deribit | duplicate | no |
| dydx | unknown | no |
| edgex | unknown | yes |
| extended | unknown | yes |
| gate | unknown | yes |
| grvt | rejected | yes |
| htx | rejected | yes |
| hyperliquid | unknown | yes |
| ig | unknown | no |
| kis | none | no |
| kraken | unknown | no |
| kucoin | unknown | yes |
| lighter | unknown | yes |
| longbridge | idempotent | no |
| mexc | unknown | yes |
| oanda | rejected | yes |
| okx | rejected | yes |
| pacifica | rejected | yes |
| paradex | rejected | yes |
| saxo | unknown | no |
| tiger | unknown | no |
| tqsdk | unknown | no |
| tradovate | unknown | no |
| webull | rejected | yes |
| zerodha | unknown | no |
<!-- client-order-traits:end -->

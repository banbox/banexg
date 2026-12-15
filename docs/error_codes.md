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
`rejected` (error, no second order), `idempotent` (the original order is returned), `duplicate` (a second order is
created, so a resend is never safe), `none` (no client order id, reconcile by venue order id only) and `unknown` (not
documented: treat a resend as unsafe). **Every adapter reports a rejected repeated client order id as
`CodeDuplicateRequest`** (the code also covers a replayed request signature or request id, where the order may equally
exist); callers recognise "duplicate client order id" by that code alone.

The adapters declare the facts as `banexg.ClientOrderTraits` through the optional `banexg.ClientOrderTraitsCapability`;
`bex.ClientOrderTraitsOf(name)` reads them without creating an instance:

- `Reuse`: the behaviour above. `Scope`: how long an id is remembered: `forever`, `open` (only open orders are checked;
  after the first order closes the same id is accepted again, so a resend creates a second order), `window` (with
  `Window`, e.g. Longbridge 10 minutes) or empty (not documented).
- `Evidence`: `documented` (an official page or official SDK source states the rule), `inferred` (an official error
  code/message implies the rule; the rule or its scope is not stated) or `unknown` (nothing reliable; `Reuse` and `Scope`
  are empty). `Source` is the official URL, `Retrieved` the date it was read, `Note` the caveats (market-specific
  differences, conflicting pages). A venue whose markets differ carries the weakest value of its markets.
- `MaxLen`, `Charset`: the documented id constraints (0 / empty: not documented). `LookupByClientID`: `FetchOrder` finds an
  order by `ParamClientOrderId` alone; `LookupClosed`: that lookup is documented to also find filled/cancelled orders
  (within the venue's retention).
- `ResendDetectable()` is true only for documented `rejected`/`idempotent` with scope `forever` or `window`. In every other
  case (including all `unknown`, `inferred`, `open`-scope and `duplicate` venues) a resend with the same id must be
  treated as able to create a second order: reconcile by lookup, and retry only with a **new** client order id once the
  order is confirmed absent.

The table is generated from the declarations and checked by `bex.TestClientOrderTraitsDoc`
(`UPDATE_DOCS=1 go test ./bex -run TestClientOrderTraitsDoc` rewrites it); `bex.TestClientOrderTraitsEvidence` requires an
evidence level for every trading venue and a source URL plus date for `documented`/`inferred`. Each adapter's
`client_order_traits.go` carries the evidence, and `client_order_dup_test.go` the official duplicate payload of the
venues with a rejection error.

<!-- client-order-traits:begin -->
| Venue | Repeated client order id | Scope | Evidence | `FetchOrder` by client id | Max length |
| --- | --- | --- | --- | --- | --- |
| alpaca | rejected | open | inferred | yes | 128 |
| aster | rejected | open | inferred | no | 36 |
| backpack | rejected | - | documented | yes | - |
| binance | rejected | open | inferred | no | 36 |
| bingx | rejected | - | inferred | yes | 40 |
| bitget | rejected | open | inferred | yes | 32 |
| bybit | rejected | - | inferred | yes, closed too | 36 |
| coinbase | idempotent | - | documented | no | - |
| cryptocom | rejected | - | inferred | yes | 36 |
| ctrader | unknown | - | unknown | no | 50 |
| deribit | unknown | - | unknown | no | 64 |
| dydx | unknown | - | unknown | no | - |
| edgex | unknown | - | unknown | yes | - |
| extended | unknown | - | unknown | yes | - |
| gate | unknown | - | unknown | yes | 28 |
| grvt | rejected | open | documented | yes | - |
| htx | unknown | - | unknown | yes, closed too | 64 |
| hyperliquid | unknown | - | unknown | yes | - |
| ig | unknown | - | unknown | no | 30 |
| kis | none | - | inferred | no | - |
| kraken | rejected | open | inferred | no | - |
| kucoin | rejected | - | inferred | yes | 40 |
| lighter | rejected | - | inferred | yes | - |
| longbridge | idempotent | window 10m0s | documented | no | - |
| mexc | unknown | - | unknown | yes | 32 |
| oanda | rejected | open | documented | yes | - |
| okx | rejected | open | documented | yes | 32 |
| pacifica | rejected | - | inferred | yes | - |
| paradex | rejected | - | inferred | yes | 64 |
| saxo | duplicate | - | documented | no | 50 |
| tiger | unknown | - | unknown | no | - |
| tqsdk | unknown | - | unknown | no | 128 |
| tradovate | unknown | - | unknown | no | 64 |
| webull | rejected | - | inferred | yes | 32 |
| zerodha | unknown | - | unknown | no | 20 |
<!-- client-order-traits:end -->

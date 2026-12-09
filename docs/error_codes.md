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

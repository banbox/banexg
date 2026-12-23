package errs

import (
	"sync"
)

const (
	CodeNetFail = -1*iota - 1
	CodeNotSupport
	CodeInvalidRequest
	CodeAccKeyError
	CodeCredsRequired
	CodeSignFail
	CodeRunTime
	CodeMarketNotLoad
	CodeUnsupportMarket
	CodeSandboxNotSupport
	CodeInvalidResponse
	CodeMarshalFail
	CodeUnmarshalFail
	CodeParamRequired
	CodeParamInvalid
	CodeWsInvalidMsg
	CodeWsReadFail
	CodeConnectFail
	CodeInvalidTimeFrame
	CodePrecDecFail
	CodeBadExgName
	CodeIOWriteFail
	CodeIOReadFail
	CodeInvalidData
	CodeExpired
	CodeNetDisable
	CodeCancel
	CodeShutdown
	CodeTimeout
	CodeOOM
	CodeSystemBusy
	CodeUnauthorized
	CodeForbidden
	CodeDataNotFound
	CodeServerError
	CodeNoTrade
	CodeRateLimit
	CodeTemporarilyBanned
	CodeExecutionUnknown
	CodeExchangeError
	CodeSymbolInvalid
	CodeMarketUnavailable
	CodeOrderNotFound
	CodeOrderRejected
	CodeInsufficientFunds
	CodeInsufficientMargin
	CodeRiskLimit
	CodePositionModeConflict
	CodeReduceOnlyRejected
	CodeDuplicateRequest
	CodeNoChange
	CodeAccountRestricted
	CodeStreamExpired
	CodeOrderWouldTrigger
	CodeOrderNotCancelable
	CodeLeverageInvalid
	CodePrecisionViolation
	CodeClockSkew // the venue refused the request timestamp: the local clock is off (the request was not executed)
)

var (
	PrintErr     func(e error) string // print string for common error
	codeNameLock = sync.Mutex{}
)

var errCodeNames = map[int]string{
	CodeNetFail:              "NetFail",
	CodeNotSupport:           "NotSupport",
	CodeInvalidRequest:       "InvalidRequest",
	CodeAccKeyError:          "AccKeyError",
	CodeCredsRequired:        "CredsRequired",
	CodeSignFail:             "SignFail",
	CodeRunTime:              "RunTime",
	CodeMarketNotLoad:        "MarketNotLoad",
	CodeUnsupportMarket:      "UnsupportMarket",
	CodeSandboxNotSupport:    "SandboxNotSupport",
	CodeInvalidResponse:      "InvalidResponse",
	CodeMarshalFail:          "MarshalFail",
	CodeUnmarshalFail:        "UnmarshalFail",
	CodeParamRequired:        "ParamRequired",
	CodeParamInvalid:         "ParamInvalid",
	CodeWsInvalidMsg:         "WsInvalidMsg",
	CodeWsReadFail:           "WsReadFail",
	CodeConnectFail:          "ConnectFail",
	CodeInvalidTimeFrame:     "InvalidTimeFrame",
	CodePrecDecFail:          "PrecDecFail",
	CodeBadExgName:           "BadExgName",
	CodeIOWriteFail:          "IOWriteFail",
	CodeIOReadFail:           "IOReadFail",
	CodeInvalidData:          "InvalidData",
	CodeExpired:              "Expired",
	CodeNetDisable:           "NetDisable",
	CodeCancel:               "Cancel",
	CodeShutdown:             "Shutdown",
	CodeTimeout:              "Timeout",
	CodeOOM:                  "OOM",
	CodeSystemBusy:           "SystemBusy",
	CodeUnauthorized:         "Unauthorized",
	CodeForbidden:            "Forbidden",
	CodeDataNotFound:         "DataNotFound",
	CodeServerError:          "ServerError",
	CodeNoTrade:              "NoTrade",
	CodeRateLimit:            "RateLimit",
	CodeTemporarilyBanned:    "TemporarilyBanned",
	CodeExecutionUnknown:     "ExecutionUnknown",
	CodeExchangeError:        "ExchangeError",
	CodeSymbolInvalid:        "SymbolInvalid",
	CodeMarketUnavailable:    "MarketUnavailable",
	CodeOrderNotFound:        "OrderNotFound",
	CodeOrderRejected:        "OrderRejected",
	CodeInsufficientFunds:    "InsufficientFunds",
	CodeInsufficientMargin:   "InsufficientMargin",
	CodeRiskLimit:            "RiskLimit",
	CodePositionModeConflict: "PositionModeConflict",
	CodeReduceOnlyRejected:   "ReduceOnlyRejected",
	CodeDuplicateRequest:     "DuplicateRequest",
	CodeNoChange:             "NoChange",
	CodeAccountRestricted:    "AccountRestricted",
	CodeStreamExpired:        "StreamExpired",
	CodeOrderWouldTrigger:    "OrderWouldTrigger",
	CodeOrderNotCancelable:   "OrderNotCancelable",
	CodeLeverageInvalid:      "LeverageInvalid",
	CodePrecisionViolation:   "PrecisionViolation",
	CodeClockSkew:            "ClockSkew",
}

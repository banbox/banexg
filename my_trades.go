package banexg

import "github.com/banbox/banexg/errs"

// MyTradesFetcher is an optional adapter capability: query the account's historical
// fills (REST). symbol may be empty for exchanges that allow listing across symbols.
// Results are ascending by time. Callers must type-assert.
type MyTradesFetcher interface {
	FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*MyTrade, *errs.Error)
}

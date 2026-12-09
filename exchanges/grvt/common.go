package grvt

import (
	"encoding/json"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// nsMs converts a unix nanosecond string to milliseconds (integer arithmetic: float64 cannot hold ns).
func nsMs(s utils.Str) int64 {
	n, err := strconv.ParseInt(string(s), 10, 64)
	if err != nil {
		return 0
	}
	return n / maxNs
}

func msNs(ms int64) string { return strconv.FormatInt(ms*maxNs, 10) }

func sideOf(isBuy bool) string {
	if isBuy {
		return banexg.OdSideBuy
	}
	return banexg.OdSideSell
}

// unwrap returns the "result" of a response and the paging cursor.
func unwrap(text string) (json.RawMessage, string, *errs.Error) {
	var rsp struct {
		Result json.RawMessage `json:"result"`
		Next   string          `json:"next"`
	}
	if err := utils.UnmarshalTo([]byte(text), &rsp); err != nil {
		return nil, "", err
	}
	return rsp.Result, rsp.Next, nil
}

// request calls an endpoint and returns its result.
func (e *Grvt) request(private bool, method string, params map[string]interface{}) (json.RawMessage, *errs.Error) {
	var text string
	var err *errs.Error
	if private {
		text, err = e.callPrivate(method, method, params)
	} else {
		text, err = e.CallApi(method, method, params)
	}
	if err != nil {
		return nil, err
	}
	res, _, err := unwrap(text)
	return res, err
}

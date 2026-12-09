package dydx

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const isoLayout = "2006-01-02T15:04:05.000Z"

func isoOf(ms int64) string { return time.UnixMilli(ms).UTC().Format(isoLayout) }

func sideOf(side string) string {
	if side == "SELL" {
		return banexg.OdSideSell
	}
	return banexg.OdSideBuy
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// infoNum reads a numeric field of the raw market info (JSON numbers or numeric strings).
func infoNum(m *banexg.Market, key string) float64 {
	switch v := m.Info.Map()[key].(type) {
	case float64:
		return v
	case string:
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	return 0
}

// get requests an endpoint and decodes the body into out.
func (e *Dydx) get(method string, params map[string]interface{}, out interface{}) *errs.Error {
	text, err := e.CallApi(method, method, params)
	if err != nil {
		return err
	}
	return utils.UnmarshalTo([]byte(text), out)
}

// getList requests an endpoint whose body is an array (or an object holding it under key) and decodes the rows.
func getList[T any](e *Dydx, method, key string, params map[string]interface{}) ([]*T, []*banexg.Info, *errs.Error) {
	text, err := e.CallApi(method, method, params)
	if err != nil {
		return nil, nil, err
	}
	raw := json.RawMessage(text)
	if key != "" {
		var obj map[string]json.RawMessage
		if err = utils.UnmarshalTo(raw, &obj); err != nil {
			return nil, nil, err
		}
		raw = obj[key]
	}
	return utils.DecodeList[T](raw)
}

// upper bound of the lock-free ticker string of a subaccount id, "address/number".
func subKey(address string, number int) string { return address + "/" + strconv.Itoa(number) }

func mustJSON(v interface{}) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

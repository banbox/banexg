package paradex

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func sideOf(side string) string {
	if side == "SELL" {
		return banexg.OdSideSell
	}
	return banexg.OdSideBuy
}

// request calls an endpoint and returns its body.
func (e *Paradex) request(private bool, method string, params map[string]interface{}) (string, *errs.Error) {
	if private {
		return e.callPrivate(method, params)
	}
	return e.CallApi(method, method, params)
}

// results returns the "results" array of a list response.
func results(text string) (json.RawMessage, *errs.Error) {
	var p page
	if err := utils.UnmarshalTo([]byte(text), &p); err != nil {
		return nil, err
	}
	return p.Results, nil
}

// listOf requests a list endpoint and decodes its results.
func listOf[T any](e *Paradex, private bool, method string, params map[string]interface{}) ([]*T, []*banexg.Info, *errs.Error) {
	text, err := e.request(private, method, params)
	if err != nil {
		return nil, nil, err
	}
	raw, err := results(text)
	if err != nil {
		return nil, nil, err
	}
	return utils.DecodeList[T](raw)
}

// pagedRows walks a cursor paged endpoint (newest first) until limit rows were read or it is exhausted.
// each decodes one page of results and returns how many rows it added.
func (e *Paradex) pagedRows(private bool, method string, base map[string]interface{}, limit int, each func(raw json.RawMessage) (int, *errs.Error)) *errs.Error {
	return utils.CursorPages(base, "page_size", maxPageSize, limit, func(req map[string]interface{}) (int, string, *errs.Error) {
		text, err := e.request(private, method, req)
		if err != nil {
			return 0, "", err
		}
		var p page
		if err = utils.UnmarshalTo([]byte(text), &p); err != nil {
			return 0, "", err
		}
		n, err := each(p.Results)
		return n, p.Next, err
	})
}

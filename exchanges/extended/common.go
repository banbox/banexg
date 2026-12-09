package extended

import (
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func sideOf(side string) string {
	if strings.EqualFold(side, "SELL") {
		return banexg.OdSideSell
	}
	return banexg.OdSideBuy
}

// marketIDs resolves symbols to market ids (loading the markets first).
func (e *Extended) marketIDs(symbols []string) ([]string, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	ids := make([]string, len(symbols))
	for i, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			return nil, err
		}
		ids[i] = m.ID
	}
	return ids, nil
}

// pagedRows walks a cursor paged endpoint (newest first) until limit rows were read or it is exhausted.
// each decodes one page and returns how many rows it added; done stops the walk (rows older than wanted).
func (e *Extended) pagedRows(method string, base map[string]interface{}, limit int, each func(text string) (n int, done bool, err *errs.Error)) *errs.Error {
	return utils.CursorPages(base, "limit", maxPageLimit, limit, func(req map[string]interface{}) (int, string, *errs.Error) {
		text, err := e.CallApi(method, method, req)
		if err != nil {
			return 0, "", err
		}
		n, done, err := each(text)
		if err != nil || done {
			return n, "", err
		}
		var env envelope
		if err = utils.UnmarshalTo([]byte(text), &env); err != nil || env.Pagination == nil {
			return n, "", err
		}
		return n, string(env.Pagination.Cursor), nil
	})
}

func sortBy[T any](rows []*T, key func(*T) int64) {
	slices.SortStableFunc(rows, func(a, b *T) int {
		ka, kb := key(a), key(b)
		switch {
		case ka < kb:
			return -1
		case ka > kb:
			return 1
		}
		return 0
	})
}

package edgex

import (
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const metaTTL = 10 * time.Minute

type metaCache struct {
	mu   sync.Mutex
	meta *Meta
	at   time.Time
}

var metaByHost sync.Map // rest host: *metaCache (the metadata is global per deployment)

func (e *Edgex) metaCache() *metaCache {
	v, _ := metaByHost.LoadOrStore(e.GetHost(HostRest), &metaCache{})
	return v.(*metaCache)
}

// envelope unwraps {"code","data"}: errors were already mapped by MapBodyError.
func envelope(text string) (json.RawMessage, *errs.Error) {
	var rsp struct {
		Data json.RawMessage `json:"data"`
	}
	if err := utils.UnmarshalTo([]byte(text), &rsp); err != nil {
		return nil, err
	}
	return rsp.Data, nil
}

// request calls an endpoint and returns its "data".
func (e *Edgex) request(method string, params map[string]interface{}) (json.RawMessage, *errs.Error) {
	text, err := e.CallApi(method, method, params)
	if err != nil {
		return nil, err
	}
	return envelope(text)
}

// pageOf requests a paginated endpoint and returns the rows and the next offset.
func (e *Edgex) pageOf(method string, params map[string]interface{}) ([]json.RawMessage, string, *errs.Error) {
	raw, err := e.request(method, params)
	if err != nil {
		return nil, "", err
	}
	var p page
	if err = utils.UnmarshalTo(raw, &p); err != nil {
		return nil, "", err
	}
	var rows []json.RawMessage
	if len(p.DataList) > 0 {
		if err = utils.UnmarshalTo(p.DataList, &rows); err != nil {
			return nil, "", err
		}
	}
	return rows, p.Next, nil
}

// loadMeta returns the cached metadata (coins, contracts, signing domain), refreshing it after metaTTL.
func (e *Edgex) loadMeta(force bool) (*Meta, *errs.Error) {
	c := e.metaCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !force && c.meta != nil && time.Since(c.at) < metaTTL {
		return c.meta, nil
	}
	raw, err := e.request(MethodMeta, nil)
	if err != nil {
		return nil, err
	}
	var m Meta
	if err = utils.UnmarshalTo(raw, &m); err != nil {
		return nil, err
	}
	c.meta, c.at = &m, time.Now()
	return &m, nil
}

func (m *Meta) coin(id string) *Coin {
	for _, c := range m.CoinList {
		if c.CoinID == id {
			return c
		}
	}
	return nil
}

func (m *Meta) contract(id string) *Contract {
	for _, c := range m.ContractList {
		if c.ContractID == id {
			return c
		}
	}
	return nil
}

func sideOf(side string) string {
	if side == "SELL" {
		return banexg.OdSideSell
	}
	return banexg.OdSideBuy
}

func msOf(s utils.Str) int64 {
	n, _ := strconv.ParseInt(string(s), 10, 64)
	return n
}

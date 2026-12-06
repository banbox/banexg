package bitget

import (
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/go-viper/mapstructure/v2"
)

func parseFloat(val string) float64 {
	out, _ := strconv.ParseFloat(val, 64)
	return out
}

func parseInt(val string) int64 {
	out, _ := strconv.ParseInt(val, 10, 64)
	return out
}

func fmtFloat(val float64) string {
	return strconv.FormatFloat(val, 'f', -1, 64)
}

// decodeResult decodes raw maps into structs; Bitget mostly sends strings but a few fields are numbers or null.
func decodeResult[T any](items any) ([]T, *errs.Error) {
	var arr []T
	dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		TagName: "json", WeaklyTypedInput: true, Squash: true, Result: &arr,
	})
	if err == nil {
		err = dec.Decode(items)
	}
	if err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	return arr, nil
}

// itemMaps converts a decoded []interface{} (or []map) payload into []map[string]interface{}.
func itemMaps(data any) []map[string]interface{} {
	switch v := data.(type) {
	case []map[string]interface{}:
		return v
	case []interface{}:
		res := make([]map[string]interface{}, 0, len(v))
		for _, it := range v {
			if mp, ok := it.(map[string]interface{}); ok {
				res = append(res, mp)
			}
		}
		return res
	case map[string]interface{}:
		return []map[string]interface{}{v}
	}
	return nil
}

// decodeItems decodes data into structs and keeps the raw map of every item for Info.
func decodeItems[T any](data any) ([]T, []map[string]interface{}, *errs.Error) {
	maps := itemMaps(data)
	arr, err := decodeResult[T](maps)
	return arr, maps, err
}

// productTypeOf returns the mix productType of a contract market.
func productTypeOf(market *banexg.Market) string {
	if market == nil || market.Info == nil {
		return ""
	}
	pt, _ := market.Info["productType"].(string)
	return pt
}

// marketTypeOfProduct maps productType (incl. the demo "s" prefixed ones) to a banexg market type.
func marketTypeOfProduct(productType string) string {
	switch {
	case productType == "" || strings.EqualFold(productType, InstTypeSpot):
		return banexg.MarketSpot
	case strings.HasSuffix(productType, "coin-futures"):
		return banexg.MarketInverse
	}
	return banexg.MarketLinear
}

// instTypeOf is the ws instType (SPOT, USDT-FUTURES, ...) of a market.
func instTypeOf(market *banexg.Market) string {
	if market.Spot {
		return InstTypeSpot
	}
	return strings.ToUpper(productTypeOf(market))
}

// productTypes returns the productTypes queried for a banexg market type; settleCoins narrows linear to USDT/USDC.
func (e *Bitget) productTypes(marketType string, settleCoins []string) []string {
	prefix := ""
	if e.Hosts.TestNet {
		prefix = "s"
	}
	switch marketType {
	case banexg.MarketInverse:
		return []string{prefix + ProdCoinFutures}
	case banexg.MarketLinear:
		var res []string
		for _, coin := range settleCoins {
			if strings.HasSuffix(strings.ToUpper(coin), "USDC") {
				res = append(res, prefix+ProdUsdcFutures)
			} else {
				res = append(res, prefix+ProdUsdtFutures)
			}
		}
		if len(res) == 0 {
			res = []string{prefix + ProdUsdtFutures}
		}
		return res
	}
	return nil
}

// marketOf finds a market by exchange id; spot and contracts share ids so the market type disambiguates.
func (e *Bitget) marketOf(id, marketType string) *banexg.Market {
	if e == nil || e.MarketsById == nil {
		return nil
	}
	if market := e.GetMarketById(id, marketType); market != nil {
		return market
	}
	e.MarketsByIdLock.Lock()
	defer e.MarketsByIdLock.Unlock()
	if list := e.MarketsById[id]; len(list) > 0 {
		return list[0]
	}
	return nil
}

// symbolOf returns the standard symbol of an exchange id, or the id itself when unknown.
func (e *Bitget) symbolOf(id, marketType string) string {
	if market := e.marketOf(id, marketType); market != nil {
		return market.Symbol
	}
	return id
}

func getString(m map[string]interface{}, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

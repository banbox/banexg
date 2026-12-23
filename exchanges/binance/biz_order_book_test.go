package binance

import (
	"testing"

	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

func TestFetchOrderBook(t *testing.T) {
	needLocal(t)
	exg := getBinance(nil)
	symbol := "ETH/USDT"
	res, err := exg.FetchOrderBook(symbol, 100, nil)
	if err != nil {
		panic(err)
	}
	log.Info("fetch order book", zap.Any("v", res))
}

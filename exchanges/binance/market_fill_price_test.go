package binance

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/banbox/banexg"
)

// The live USD-M new order response of a filled market order (2026-12): executedQty but no avgPrice/cumQuote,
// although newOrderRespType=RESULT was sent. The order query carries both.
const marketNewRsp = `{"clientOrderId":"c1","closePosition":false,"cumQty":"102","executedQty":"102","goodTillDate":0,"orderId":1001,"origQty":"102","origType":"MARKET","positionSide":"BOTH","price":"0.000000","priceMatch":"NONE","priceProtect":false,"reduceOnly":false,"selfTradePreventionMode":"EXPIRE_MAKER","side":"BUY","status":"FILLED","stopPrice":"0.000000","symbol":"BTCUSDT","timeInForce":"GTC","type":"MARKET","updateTime":1798007151218,"workingType":"CONTRACT_PRICE"}`

const marketQueryRsp = `{"avgPrice":"0.049510","clientOrderId":"c1","closePosition":false,"cumQuote":"5.050020","executedQty":"102","goodTillDate":0,"orderId":1001,"origQty":"102","origType":"MARKET","positionSide":"BOTH","price":"0.000000","priceMatch":"NONE","priceProtect":false,"reduceOnly":false,"selfTradePreventionMode":"EXPIRE_MAKER","side":"BUY","status":"FILLED","stopPrice":"0.000000","symbol":"BTCUSDT","time":1798007151218,"timeInForce":"GTC","type":"MARKET","updateTime":1798007151218,"workingType":"CONTRACT_PRICE"}`

func TestCreateOrderFillsAveragePrice(t *testing.T) {
	for _, tc := range []struct {
		name      string
		query     string
		wantAvg   float64
		wantCost  float64
		queryCode int
	}{
		{"query", marketQueryRsp, 0.04951, 5.05002, 200},
		{"query fails", `{"code":-2013,"msg":"Order does not exist."}`, 0, 0, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			queries := 0
			e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					queries++
					w.WriteHeader(tc.queryCode)
					fmt.Fprint(w, tc.query)
					return
				}
				fmt.Fprint(w, marketNewRsp)
			})
			market := e.Markets["BTC/USDT:USDT"]
			market.Info = banexg.InfoOf(map[string]interface{}{"orderTypes": []interface{}{"MARKET"}})
			market.Contract = true
			market.Precision = &banexg.Precision{Price: 0.00001, Amount: 1, ModePrice: banexg.PrecModeTickSize, ModeAmount: banexg.PrecModeTickSize}
			od, err := e.CreateOrder(market.Symbol, "market", "buy", 102, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			if queries != 1 || od.ID != "1001" || od.Filled != 102 || od.Status != "filled" || od.Average != tc.wantAvg || od.Cost != tc.wantCost {
				t.Fatalf("queries=%d order=%+v", queries, od)
			}
		})
	}
}

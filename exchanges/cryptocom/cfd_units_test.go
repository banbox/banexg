package cryptocom

import (
	"testing"

	"github.com/banbox/banexg"
)

// Every listed contract_size is 1 today; a synthetic CFD of 10 units pins that lot-quoted amounts are not converted
// (the caller applies ContractSize itself).
func TestCfdAmountsStayInContracts(t *testing.T) {
	it := &Instrument{Symbol: "TSLAUSD-PERP", InstType: instPerp, BaseCcy: "TSLA", QuoteCcy: "USD", ContractSize: 10, ProductType: "EQUITY"}
	cfd := parseInstrument(it)
	it.ProductType = productCrypto
	coin := parseInstrument(it)
	if cfd.Asset != banexg.AssetCFD || amountMul(cfd) != 1 || banexg.SizeMul(cfd) != 10 || amountMul(coin) != 10 {
		t.Fatalf("multipliers: cfd %v/%v coin %v", amountMul(cfd), banexg.SizeMul(cfd), amountMul(coin))
	}
	exg := newTestExg(t)
	exg.Markets = banexg.MarketMap{cfd.Symbol: cfd}
	exg.MarketsById = banexg.MarketArrMap{cfd.ID: {cfd}}
	od := exg.parseOrder(&OrderRsp{Instrument: cfd.ID, Quantity: 3, CumQuantity: 2, AvgPrice: 100, CumValue: 2000}, nil)
	if od.Amount != 3 || od.Filled != 2 {
		t.Fatalf("order: %v %v", od.Amount, od.Filled)
	}
	pos := exg.parsePosition(&PositionRsp{Instrument: cfd.ID, Quantity: 2, Cost: 2000, MarkPrice: 110}, nil)
	if pos.Contracts != 2 || pos.ContractSize != 10 || pos.EntryPrice != 100 || pos.Notional != 2200 {
		t.Fatalf("position: %+v", pos)
	}
}

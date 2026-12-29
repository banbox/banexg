package banexg

import "testing"

func TestSumFees(t *testing.T) {
	usdt := &Fee{Currency: "USDT", Cost: 0.1, QuoteCost: 0.1}
	bnb := &Fee{Currency: "BNB", Cost: 0.0002}
	if got := SumFees([]*Fee{usdt, {Currency: "USDT", Cost: 0.2, QuoteCost: 0.2}}); got.Currency != "USDT" || got.Cost != 0.3 || got.QuoteCost != 0.3 {
		t.Fatalf("%+v", got)
	}
	if got := SumFees([]*Fee{bnb, bnb}); got.Currency != "BNB" || got.Cost != 0.0004 || got.QuoteCost != 0 {
		t.Fatalf("%+v", got)
	}
	if got := SumFees([]*Fee{usdt, bnb}); got.Currency != "" || got.Cost != 0 || got.QuoteCost != 0 {
		t.Fatalf("mixed currencies must not be added: %+v", got)
	}
	if got := SumFees([]*Fee{{Currency: "USDT"}, bnb, nil}); got.Currency != "BNB" || got.Cost != 0.0002 {
		t.Fatalf("zero fees do not mix: %+v", got)
	}
	if SumFees(nil) != nil {
		t.Fatal("no fees, no sum")
	}
}

func TestMergeMyTradesDoesNotAddCurrencies(t *testing.T) {
	mk := func(id string, fee *Fee) *MyTrade {
		return &MyTrade{Trade: Trade{ID: id, Order: "1", Symbol: "A/USDT", Side: OdSideBuy, Amount: 1, Price: 1, Cost: 1, Fee: fee}, Filled: 1, Average: 1}
	}
	od, err := MergeMyTrades([]*MyTrade{mk("1", &Fee{Currency: "USDT", Cost: 0.1}), mk("2", &Fee{Currency: "BNB", Cost: 0.2})})
	if err != nil || od.Fee.Currency != "" || od.Fee.Cost != 0 || od.Trades[1].Fee.Currency != "BNB" {
		t.Fatalf("%v %+v", err, od.Fee)
	}
}

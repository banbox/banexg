package kis

import (
	"net/http"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestCreateOrderBodies(t *testing.T) {
	s := stubServer(t, nil, nil)
	type want struct {
		tr, dvsn, unpr, qty, sllType string
	}
	cases := []struct {
		name   string
		odType string
		side   string
		amount float64
		price  float64
		params map[string]interface{}
		want   want
	}{
		{"limit buy", "limit", "buy", 10, 71000, nil, want{"TTTC0012U", "00", "71000", "10", ""}},
		{"market buy sends no price", "market", "buy", 10, 71000, nil, want{"TTTC0012U", "01", "0", "10", ""}},
		{"limit sell rounds to the tick", "limit", "sell", 3, 71234, nil, want{"TTTC0011U", "00", "71200", "3", "01"}},
		{"low price tick", "limit", "buy", 1, 1500.4, nil, want{"TTTC0012U", "00", "1500", "1", ""}},
		{"ioc limit", "limit", "buy", 1, 71000, map[string]interface{}{banexg.ParamTimeInForce: "IOC"}, want{"TTTC0012U", "11", "71000", "1", ""}},
		{"fok market", "market", "sell", 1, 0, map[string]interface{}{banexg.ParamTimeInForce: "FOK"}, want{"TTTC0011U", "14", "0", "1", "01"}},
		{"raw best limit", "limit", "buy", 1, 71000, map[string]interface{}{ParamOrdDvsn: "03"}, want{"TTTC0012U", "03", "0", "1", ""}},
		{"sell type", "limit", "sell", 1, 71000, map[string]interface{}{ParamSellType: "05"}, want{"TTTC0011U", "00", "71000", "1", "05"}},
	}
	for _, c := range cases {
		od, err := s.exg.CreateOrder("005930.KS", c.odType, c.side, c.amount, c.price, c.params)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		f, r := s.form("/order-cash"), s.last("/order-cash")
		if r.Header.Get("tr_id") != c.want.tr || f["ORD_DVSN"] != c.want.dvsn || f["ORD_UNPR"] != c.want.unpr || f["ORD_QTY"] != c.want.qty ||
			f["SLL_TYPE"] != c.want.sllType || f["PDNO"] != "005930" || f["CANO"] != "12345678" || f["ACNT_PRDT_CD"] != "01" ||
			f["EXCG_ID_DVSN_CD"] != "KRX" {
			t.Errorf("%s: %s %v", c.name, r.Header.Get("tr_id"), f)
		}
		if od.ID != "0000117057" || od.Status != banexg.OdStatusOpen || od.Symbol != "005930.KS" || od.Amount != c.amount {
			t.Errorf("%s: order %+v", c.name, od)
		}
	}
	if od, _ := s.exg.CreateOrder("005930.KS", "market", "buy", 1, 0, nil); od.Type != banexg.OdTypeMarket || od.Price != 0 {
		t.Fatalf("market order: %+v", od)
	}
	if _, err := s.exg.CreateOrder("005930.KS", "limit", "buy", 1, 71000, map[string]interface{}{ParamExchange: "SOR"}); err != nil {
		t.Fatal(err)
	}
	if f := s.form("/order-cash"); f["EXCG_ID_DVSN_CD"] != "SOR" {
		t.Fatalf("exchange: %v", f)
	}
}

func TestCreateOrderRejectsUnsupported(t *testing.T) {
	s := stubServer(t, nil, nil)
	n := len(s.requests("/order-cash"))
	cases := map[string]func() *errs.Error{
		"gtc": func() *errs.Error {
			return orderErr(s, "limit", 1, 71000, map[string]interface{}{banexg.ParamTimeInForce: "GTC"})
		},
		"clientid": func() *errs.Error {
			return orderErr(s, "limit", 1, 71000, map[string]interface{}{banexg.ParamClientOrderId: "x"})
		},
		"postonly": func() *errs.Error {
			return orderErr(s, "limit", 1, 71000, map[string]interface{}{banexg.ParamPostOnly: true})
		},
		"stop":       func() *errs.Error { return orderErr(s, "stop_market", 1, 71000, nil) },
		"no price":   func() *errs.Error { return orderErr(s, "limit", 1, 0, nil) },
		"zero qty":   func() *errs.Error { return orderErr(s, "limit", 0, 71000, nil) },
		"bad side":   func() *errs.Error { _, err := s.exg.CreateOrder("005930.KS", "limit", "hold", 1, 1, nil); return err },
		"bad symbol": func() *errs.Error { _, err := s.exg.CreateOrder("AAPL.US", "limit", "buy", 1, 1, nil); return err },
	}
	for name, fn := range cases {
		if err := fn(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if got := len(s.requests("/order-cash")); got != n {
		t.Fatalf("rejected orders reached the server: %d", got-n)
	}
}

func orderErr(s *stub, odType string, amount, price float64, params map[string]interface{}) *errs.Error {
	_, err := s.exg.CreateOrder("005930.KS", odType, "buy", amount, price, params)
	return err
}

func TestFetchOrders(t *testing.T) {
	s := stubServer(t, nil, nil)
	od, err := s.exg.FetchOrder("005930.KS", "0000117057", nil)
	if err != nil {
		t.Fatal(err)
	}
	if od.Status != banexg.OdStatusPartFilled || od.Filled != 4 || od.Remaining != 6 || od.Amount != 10 || od.Average != 71000 ||
		od.Cost != 284000 || od.Price != 71000 || od.Side != "buy" || od.Type != "limit" || od.Symbol != "005930.KS" ||
		od.Fee == nil || od.Fee.Cost != 43 || od.Timestamp == 0 {
		t.Fatalf("order: %+v", od)
	}
	if time.UnixMilli(od.Timestamp).In(seoul).Format("150405") != "091000" {
		t.Fatalf("time: %v", time.UnixMilli(od.Timestamp).In(seoul))
	}
	f := s.form("/inquire-daily-ccld")
	if s.last("/inquire-daily-ccld").Header.Get("tr_id") != "TTTC0081R" || f["ODNO"] != "0000117057" || f["CCLD_DVSN"] != "00" || f["EXCG_ID_DVSN_CD"] != "ALL" {
		t.Fatalf("request: %v", f)
	}
	if _, err = s.exg.FetchOrder("005930.KS", "0000999999", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("missing order: %v", err)
	}
	orders, err := s.exg.FetchOrders("", 0, 0, nil)
	if err != nil || len(orders) != 4 {
		t.Fatalf("orders: %v %d", err, len(orders))
	}
	want := map[string]string{"0000117057": banexg.OdStatusPartFilled, "0000117058": banexg.OdStatusFilled,
		"0000117059": banexg.OdStatusCanceled, "0000117001": banexg.OdStatusExpired}
	for _, o := range orders {
		if o.Status != want[o.ID] {
			t.Errorf("%s status %s, want %s", o.ID, o.Status, want[o.ID])
		}
	}
	if o := orders[1]; o.Side != "sell" || o.Type != "market" || o.Symbol != "000660.KS" || o.Remaining != 0 {
		t.Fatalf("market sell: %+v", o)
	}
	if o := orders[3]; o.Remaining != 0 {
		t.Fatalf("expired order keeps no remaining: %+v", o)
	}
	open, err := s.exg.FetchOpenOrders("005930.KS", 0, 0, nil)
	if err != nil || len(open) != 1 || open[0].ID != "0000117057" {
		t.Fatalf("open: %v %+v", err, open)
	}
	f = s.form("/inquire-daily-ccld")
	if f["CCLD_DVSN"] != "02" || f["PDNO"] != "005930" || f["INQR_STRT_DT"] != f["INQR_END_DT"] {
		t.Fatalf("open request: %v", f)
	}
	// history older than 3 months uses the archive TR
	old := time.Now().AddDate(0, -6, 0).UnixMilli()
	if _, err = s.exg.FetchOrders("", old, 0, map[string]interface{}{banexg.ParamUntil: old + 86400000}); err != nil {
		t.Fatal(err)
	}
	if s.last("/inquire-daily-ccld").Header.Get("tr_id") != "CTSC9215R" {
		t.Fatalf("archive tr: %v", s.last("/inquire-daily-ccld").Header)
	}
}

func TestCancelAndEditOrder(t *testing.T) {
	s := stubServer(t, nil, nil)
	od, err := s.exg.CancelOrder("0000117059", "005930.KS", nil)
	if err != nil || od.Status != banexg.OdStatusCanceling || od.ID != "0000117059" {
		t.Fatalf("cancel: %v %+v", err, od)
	}
	f := s.form("/order-rvsecncl")
	if s.last("/order-rvsecncl").Header.Get("tr_id") != "TTTC0013U" || f["KRX_FWDG_ORD_ORGNO"] != "06010" || f["ORGN_ODNO"] != "0000117059" ||
		f["RVSE_CNCL_DVSN_CD"] != "02" || f["QTY_ALL_ORD_YN"] != "Y" || f["ORD_QTY"] != "0" || f["EXCG_ID_DVSN_CD"] != "KRX" || f["CANO"] != "12345678" {
		t.Fatalf("cancel request: %v", f)
	}
	// revise the price, keeping the remaining quantity and the division of the original limit order
	od, err = s.exg.EditOrder("005930.KS", "0000117057", "buy", 0, 71550, nil)
	if err != nil {
		t.Fatal(err)
	}
	f = s.form("/order-rvsecncl")
	if f["RVSE_CNCL_DVSN_CD"] != "01" || f["ORD_DVSN"] != "00" || f["ORD_UNPR"] != "71600" || f["ORD_QTY"] != "0" || f["QTY_ALL_ORD_YN"] != "Y" ||
		f["KRX_FWDG_ORD_ORGNO"] != "06010" {
		t.Fatalf("edit request: %v", f)
	}
	if od.ID != "0000117057" || od.Price != 71600 || od.Amount != 6 || od.Remaining != 6 || od.Filled != 0 || od.Status != banexg.OdStatusOpen {
		t.Fatalf("edit result: %+v", od)
	}
	// a new quantity
	if _, err = s.exg.EditOrder("005930.KS", "0000117057", "buy", 3, 0, nil); err != nil {
		t.Fatal(err)
	}
	if f = s.form("/order-rvsecncl"); f["ORD_QTY"] != "3" || f["QTY_ALL_ORD_YN"] != "N" || f["ORD_UNPR"] != "71000" {
		t.Fatalf("edit qty: %v", f)
	}
}

func TestCancelFallsBackToTheOrderOfThisSession(t *testing.T) {
	s := stubServer(t, map[string]handler{"GET /uapi/domestic-stock/v1/trading/inquire-daily-ccld": fixed(200,
		`{"output1":[],"output2":{},"rt_cd":"0","msg_cd":"KIOK0510","msg1":"ok"}`)}, nil)
	if _, err := s.exg.CancelOrder("0000555555", "005930.KS", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("unknown order: %v", err)
	}
	od, err := s.exg.CreateOrder("005930.KS", "limit", "buy", 1, 71000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.exg.CancelOrder(od.ID, "005930.KS", nil); err != nil {
		t.Fatal(err)
	}
	if f := s.form("/order-rvsecncl"); f["KRX_FWDG_ORD_ORGNO"] != "91252" {
		t.Fatalf("branch of the new order: %v", f)
	}
}

func TestHistoryPagination(t *testing.T) {
	calls := 0
	s := stubServer(t, map[string]handler{"GET /uapi/domestic-stock/v1/trading/inquire-daily-ccld": func(w http.ResponseWriter, r *http.Request) (int, string) {
		calls++
		if calls == 1 {
			w.Header().Set("tr_cont", "F")
			return 200, `{"ctx_area_fk100":"A","ctx_area_nk100":"B","output1":[{"ord_dt":"20260101","odno":"1","pdno":"005930","ord_qty":"1"}],"rt_cd":"0"}`
		}
		if r.Header.Get("tr_cont") != "N" || r.URL.Query().Get("CTX_AREA_FK100") != "A" || r.URL.Query().Get("CTX_AREA_NK100") != "B" {
			return 400, "bad continuation"
		}
		return 200, `{"output1":[{"ord_dt":"20260101","odno":"2","pdno":"005930","ord_qty":"1"}],"rt_cd":"0"}`
	}}, nil)
	orders, err := s.exg.FetchOrders("", 0, 0, nil)
	if err != nil || len(orders) != 2 || orders[1].ID != "2" {
		t.Fatalf("%v %+v", err, orders)
	}
	calls = 0
	orders, err = s.exg.FetchOrders("", 0, 1, nil)
	if err != nil || len(orders) != 1 || calls != 1 {
		t.Fatalf("limit: %v %d calls=%d", err, len(orders), calls)
	}
}

// The trading unit of the master file is the board lot, not the amount step: amounts stay shares and an order that
// is not a whole number of lots is rejected instead of rounded.
func TestBoardLot(t *testing.T) {
	m := buildMarket("123456", "KR7123456007", boardKOSPI, "lot", "ST", 10, 5000, "")
	if m.Precision.Amount != 1 || m.Stock.LotSize != 10 || m.Limits.Amount.Min != 10 || m.ExgReal != "XKRX" || m.Calendar != "" {
		t.Fatalf("%+v %+v", m.Precision, m.Stock)
	}
	s := stubServer(t, nil, nil)
	s.exg.AddMarkets(m)
	if _, err := s.exg.CreateOrder(m.Symbol, "limit", "buy", 15, 5000, nil); err == nil || err.Code != errs.CodePrecisionViolation {
		t.Fatalf("15 shares of a 10 lot: %v", err)
	}
	if m.Rules.MinBuyQty != 10 || m.Rules.BuyQtyStep != 10 {
		t.Fatalf("lot rules %+v", m.Rules)
	}
}

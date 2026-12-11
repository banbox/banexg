package ustreasury

import (
	"encoding/json"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var readFile = banexgtest.Fixture

func TestTenorKey(t *testing.T) {
	cases := map[string]string{"1 Mo": "1M", "1.5 Month": "1.5M", "2 Mo": "2M", "1 Yr": "1Y", "30 Yr": "30Y", "5 YR": "5Y", "Date": ""}
	for in, want := range cases {
		if got := tenorKey(in); got != want {
			t.Errorf("tenorKey(%q)=%q want %q", in, got, want)
		}
	}
}

func TestParseCurves(t *testing.T) {
	items, err := parseCurves(CurvePar, readFile(t, "par_2024_sample.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 4 || items[0].Time >= items[3].Time {
		t.Fatalf("want 4 ascending curves, got %d", len(items))
	}
	first := items[0] // 2024-01-02
	if first.Time != 1704153600000 || first.Yields["10Y"] != 0.0395 || first.Yields["1M"] != 0.0555 || len(first.Yields) != 13 {
		t.Fatalf("bad first curve: %+v", first)
	}
	real, err := parseCurves(CurveReal, readFile(t, "real_2026_sample.csv"))
	if err != nil || len(real) != 2 || real[1].Yields["5Y"] != 0.0273 || real[1].Yields["30Y"] != 0.0324 {
		t.Fatalf("bad real curve: %+v %v", real, err)
	}
}

func TestParseCurvesMissingCells(t *testing.T) {
	items, err := parseCurves(CurvePar, "Date,\"1 Mo\",\"1.5 Month\",\"2 Yr\"\n02/03/2025,4.30,N/A,4.20\n02/04/2025,,,\n")
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %v", items, err)
	}
	if _, ok := items[0].Yields["1.5M"]; ok || items[0].Yields["2Y"] != 0.042 {
		t.Fatalf("bad yields %+v", items[0].Yields)
	}
}

func TestIsin(t *testing.T) {
	// Apple Inc: CUSIP 037833100 -> US0378331005 (ISO 6166 example).
	if got := isinOf("037833100"); got != "US0378331005" {
		t.Fatalf("got %s", got)
	}
}

func loadAuctions(t *testing.T) []map[string]interface{} {
	var rsp struct {
		Data []map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal([]byte(readFile(t, "auctions_sample.json")), &rsp); err != nil {
		t.Fatal(err)
	}
	return rsp.Data
}

func TestBondFromAuctions(t *testing.T) {
	rows := uniqueByCusip(loadAuctions(t))
	if len(rows) != 4 {
		t.Fatalf("want 4 unique cusips, got %d", len(rows))
	}
	bond := bondFromRow(rows["912810UX4"])
	if bond.Coupon != 0.05125 || bond.CouponFreq != 2 || bond.DayCount != "ACT/ACT" || bond.CUSIP != "912810UX4" ||
		bond.ISIN != isinOf("912810UX4") || bond.Maturity != 2417904000000 || bond.IssueTime != 1788134400000 || bond.Type != "Bond" {
		t.Fatalf("bad bond %+v", bond)
	}
	if bond.QtyUnit != banexg.BondQtyFace || bond.QuoteMode != banexg.BondQuoteClean {
		t.Fatalf("Treasury quantity/quote convention: %+v", bond)
	}
	bill := bondFromRow(rows["912797TM9"])
	if bill.Coupon != 0 || bill.CouponFreq != 0 || bill.DayCount != "ACT/360" || bill.Type != "Bill" {
		t.Fatalf("bad bill %+v", bill)
	}
	frn := bondFromRow(rows["91282CRD5"])
	if frn.Coupon != 0 || frn.CouponFreq != 4 || frn.Info.Map()["floating_rate"] != "Yes" || frn.Type != "FRN" {
		t.Fatalf("bad frn %+v", frn)
	}
	// the market carries the same terms
	m := bondMarket(rows["912810UX4"], 1788134400000)
	if m.Bond == nil || m.Bond.CUSIP != bond.CUSIP || m.Bond.Maturity != bond.Maturity || m.Bond.Coupon != bond.Coupon || m.ID != "912810UX4" || m.Asset != banexg.AssetBond || m.Bond.Type != "Bond" {
		t.Fatalf("bad market %+v", m)
	}
	tips := map[string]interface{}{"cusip": "X", "security_type": "Note", "inflation_index_security": "Yes", "floating_rate": "No"}
	if got := bondType(tips); got != "TIPS" {
		t.Fatalf("tips type %q", got)
	}
}

func TestParseFredObs(t *testing.T) {
	ks, err := parseFredObs(readFile(t, "fred_dgs10_sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ks) != 3 { // "." dropped
		t.Fatalf("want 3, got %d", len(ks))
	}
	k := ks[0]
	if k.Time != 1795564800000 || k.Open != 4.98 || k.High != 4.98 || k.Low != 4.98 || k.Close != 4.98 || k.Volume != 0 {
		t.Fatalf("bad kline %+v", k)
	}
	if ks[1].Close != 5.00 {
		t.Fatalf("missing value not skipped: %+v", ks[1])
	}
}

func TestFredNeedsKey(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = exg.FetchOHLCV("DGS10", "1d", 0, 5, nil)
	if err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("want CredsRequired, got %v", err)
	}
	if _, err = exg.FetchOHLCV("DGS10", "1h", 0, 5, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("want InvalidTimeFrame, got %v", err)
	}
	if _, err = exg.FetchYieldCurves("bogus", 0, 1, nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("want ParamInvalid, got %v", err)
	}
}

func TestSignFred(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "k123"})
	if err != nil {
		t.Fatal(err)
	}
	api := exg.Apis[MethodFredObs]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(api, map[string]interface{}{"series_id": "DGS10"})
	if req.Error != nil || req.Url != "https://api.stlouisfed.org/fred/series/observations?api_key=k123&series_id=DGS10" &&
		req.Url != "https://api.stlouisfed.org/fred/series/observations?series_id=DGS10&api_key=k123" {
		t.Fatalf("bad req %+v", req)
	}
	api = exg.Apis[MethodTreasuryRate]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req = exg.Sign(api, map[string]interface{}{"year": 2025})
	if req.Error != nil || req.Url != "https://home.treasury.gov/resource-center/data-chart-center/interest-rates/daily-treasury-rates.csv/2025/all" {
		t.Fatalf("bad req %+v", req)
	}
}

func TestMapApiError(t *testing.T) {
	api := &banexg.Entry{Host: HostFred}
	err := mapApiError(api, 400, `{"error_code":400,"error_message":"Bad Request.  The value for variable api_key is not registered."}`)
	if err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("got %v", err)
	}
	err = mapApiError(api, 400, `{"error_code":400,"error_message":"Bad Request.  The series does not exist."}`)
	if err == nil || err.Code != errs.CodeInvalidRequest {
		t.Fatalf("got %v", err)
	}
	if mapApiError(api, 500, `{}`) != nil {
		t.Fatal("non-400 must fall back")
	}
}

func TestCapabilities(t *testing.T) {
	exg, _ := New(nil)
	var v banexg.Venue = exg
	if _, ok := v.(banexg.OrderTrader); ok {
		t.Fatal("a read-only data source must not be an OrderTrader")
	}
	if _, ok := v.(banexg.OHLCVFetcher); !ok {
		t.Fatal("must be an OHLCVFetcher")
	}
	if exg.HasApi(banexg.ApiCreateOrder, "") || !exg.HasApi(banexg.ApiFetchOHLCV, "") {
		t.Fatal("bad Has table")
	}
}

// A missing date is 0, not the year 1 of Go's zero time.
func TestBondWithoutDates(t *testing.T) {
	m := bondMarket(map[string]interface{}{"cusip": "912828YB0", "maturity_date": "null"}, 1)
	if m.Expiry != 0 || m.ExpiryDatetime != "" || m.Created != 0 {
		t.Fatalf("%d %q %d", m.Expiry, m.ExpiryDatetime, m.Created)
	}
}

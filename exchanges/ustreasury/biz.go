package ustreasury

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/shopspring/decimal"
)

// makeSign builds plain GET requests: fills {placeholders} of the path, and adds the
// FRED api_key from the account credentials.
func makeSign(e *USTreasury) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		accID := e.PopAccName(params)
		private := api.Auth
		if private {
			if len(e.Accounts) == 0 {
				return &banexg.HttpReq{Private: true, Error: errs.NewMsg(errs.CodeCredsRequired,
					"FRED requires a free API key: set option ApiKey (https://fred.stlouisfed.org/docs/api/api_key.html)")}
			}
			var creds *banexg.Credential
			var err *errs.Error
			if accID, creds, err = e.GetAccountCreds(accID); err != nil {
				return &banexg.HttpReq{Private: true, Error: err}
			}
			params["api_key"] = creds.ApiKey
		}
		reqUrl, err := utils.FillPath(api.Url, params)
		if err != nil {
			return &banexg.HttpReq{Error: err, Private: private}
		}
		if len(params) > 0 {
			reqUrl += "?" + utils.UrlEncodeMap(params, true)
		}
		return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: api.Method, Headers: http.Header{}, Private: private}
	}
}

// mapApiError turns the message of a 400 response (FRED/FiscalData JSON) into an error.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var body struct {
		ErrorMessage string `json:"error_message"`
		Message      string `json:"message"`
	}
	if status != http.StatusBadRequest || json.Unmarshal([]byte(content), &body) != nil {
		return nil
	}
	msg := body.ErrorMessage + body.Message
	if msg == "" {
		return nil
	}
	code := errs.CodeInvalidRequest
	if api.Host == HostFred && strings.Contains(msg, "api_key") {
		code = errs.CodeUnauthorized
	}
	return errs.NewMsg(code, "%s", msg)
}

func parseDay(layout, s string) (int64, error) {
	t, err := time.Parse(layout, s)
	if err != nil {
		return 0, err // not the year 1 of a zero time
	}
	return t.UnixMilli(), nil
}

// val reads a FiscalData string field; the API encodes missing values as "null".
func val(row map[string]interface{}, key string) string {
	s, _ := row[key].(string)
	if s == "null" {
		return ""
	}
	return s
}

// pctToRatio converts a percent string ("4.28") to a ratio (0.0428) without float error.
func pctToRatio(s string) (float64, bool) {
	d, err := decimal.NewFromString(s)
	if err != nil {
		return 0, false
	}
	f, _ := d.Shift(-2).Float64()
	return f, true
}

func fmtDay(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(treasuryDay)
}

/*
**************************   Securities (FiscalData)   **************************
 */

// fetchAuctions pages through auctions_query and returns the raw rows.
func (e *USTreasury) fetchAuctions(caller string, params map[string]interface{}) ([]map[string]interface{}, *errs.Error) {
	var rows []map[string]interface{}
	for page := 1; ; page++ {
		args := utils.SafeParams(params)
		args["page[size]"] = fiscalPage
		args["page[number]"] = page
		content, err := e.CallApi(caller, MethodAuctions, args)
		if err != nil {
			return nil, err
		}
		var rsp struct {
			Data []map[string]interface{} `json:"data"`
			Meta struct {
				TotalPages int `json:"total-pages"`
			} `json:"meta"`
		}
		if err_ := json.Unmarshal([]byte(content), &rsp); err_ != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err_)
		}
		rows = append(rows, rsp.Data...)
		if page >= rsp.Meta.TotalPages {
			return rows, nil
		}
	}
}

// uniqueByCusip keeps one row per CUSIP. Reopenings repeat a CUSIP, and the rows of
// auctions without published results have no coupon, so a row with a rate wins.
// rows are expected newest auction first.
func uniqueByCusip(rows []map[string]interface{}) map[string]map[string]interface{} {
	res := make(map[string]map[string]interface{})
	for _, r := range rows {
		c := val(r, "cusip")
		if c == "" {
			continue
		}
		if old, ok := res[c]; !ok || (val(old, "int_rate") == "" && val(r, "int_rate") != "") {
			res[c] = r
		}
	}
	return res
}

var couponFreqs = map[string]int{"Annual": 1, "Semi-Annual": 2, "Quarterly": 4, "Monthly": 12}

func bondFromRow(r map[string]interface{}) *banexg.BondInfo {
	cusip := val(r, "cusip")
	b := &banexg.BondInfo{
		Symbol:     cusip,
		ISIN:       isinOf(cusip),
		CUSIP:      cusip,
		Type:       bondType(r),
		Issuer:     issuer,
		Currency:   currency,
		FaceValue:  faceValue,
		CouponFreq: couponFreqs[val(r, "int_payment_frequency")],
		DayCount:   "ACT/ACT",
		// US Treasury market convention: prices per 100 of face without the accrued interest, quantities in face value.
		// The adapter only lists securities (auction data), it does not trade them.
		QtyUnit:   banexg.BondQtyFace,
		QuoteMode: banexg.BondQuoteClean,
		Info:      banexg.InfoOf(r),
	}
	b.Coupon, _ = pctToRatio(val(r, "int_rate"))
	if val(r, "security_type") == "Bill" {
		b.DayCount = "ACT/360"
	}
	issueDate := val(r, "original_issue_date")
	if issueDate == "" {
		issueDate = val(r, "issue_date")
	}
	b.IssueTime, _ = parseDay(treasuryDay, issueDate)
	b.Maturity, _ = parseDay(treasuryDay, val(r, "maturity_date"))
	return b
}

// bondType is the security_type (Bill/Note/Bond), or FRN / TIPS for the floating rate and inflation indexed notes
// and bonds the feed flags in separate columns.
func bondType(r map[string]interface{}) string {
	switch {
	case val(r, "floating_rate") == "Yes":
		return "FRN"
	case val(r, "inflation_index_security") == "Yes":
		return "TIPS"
	}
	return val(r, "security_type")
}

// bondMarket is the market of a security: the instrument catalog entry carrying its terms in Market.Bond.
func bondMarket(r map[string]interface{}, now int64) *banexg.Market {
	b := bondFromRow(r)
	expiry := ""
	if b.Maturity != 0 {
		expiry = fmtDay(b.Maturity)
	}
	return &banexg.Market{
		ID: b.CUSIP, Symbol: b.CUSIP, Base: b.CUSIP, BaseID: b.CUSIP, Quote: currency, QuoteID: currency,
		Settle: currency, SettleID: currency, Type: banexg.MarketSpot, Asset: banexg.AssetBond, Spot: true,
		Active: b.IssueTime <= now, Expiry: b.Maturity, ExpiryDatetime: expiry, Created: b.IssueTime,
		Precision: &banexg.Precision{}, Limits: banexg.MarketLimits{}, Bond: b, Info: banexg.InfoOf(r),
	}
}

// isinOf derives the US ISIN of a CUSIP (country code + CUSIP + Luhn check digit).
func isinOf(cusip string) string {
	base := "US" + cusip
	var digits []int
	for _, c := range base {
		if c >= 'A' && c <= 'Z' {
			v := int(c-'A') + 10
			digits = append(digits, v/10, v%10)
		} else {
			digits = append(digits, int(c-'0'))
		}
	}
	sum, double := 0, true
	for i := len(digits) - 1; i >= 0; i-- {
		d := digits[i]
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return base + strconv.Itoa((10-sum%10)%10)
}

func makeFetchMarkets(e *USTreasury) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		now := e.MilliSeconds()
		rows, err := e.fetchAuctions("FetchMarkets", map[string]interface{}{
			"fields": auctionFields,
			"filter": "maturity_date:gte:" + fmtDay(now),
			"sort":   "-auction_date",
		})
		if err != nil {
			return nil, err
		}
		result := make(banexg.MarketMap)
		for cusip, r := range uniqueByCusip(rows) {
			result[cusip] = bondMarket(r, now)
		}
		return result, nil
	}
}

// FetchBondInfo returns the terms of a Treasury security by CUSIP or US ISIN.
func (e *USTreasury) FetchBondInfo(symbol string, params map[string]interface{}) (*banexg.BondInfo, *errs.Error) {
	cusip := symbol
	if len(symbol) == 12 && strings.HasPrefix(symbol, "US") {
		cusip = symbol[2:11]
	}
	rows, err := e.fetchAuctions("FetchBondInfo", map[string]interface{}{
		"filter": "cusip:eq:" + cusip,
		"sort":   "-auction_date",
	})
	if err != nil {
		return nil, err
	}
	row, ok := uniqueByCusip(rows)[cusip]
	if !ok {
		return nil, errs.NewMsg(errs.CodeSymbolInvalid, "unknown Treasury CUSIP: %s", symbol)
	}
	return bondFromRow(row), nil
}

/*
**************************   Yield curves (home.treasury.gov)   **************************
 */

// tenorKey converts a feed column such as "1 Mo", "1.5 Month", "10 Yr", "5 YR" into "1M", "1.5M", "10Y", "5Y".
func tenorKey(col string) string {
	parts := strings.Fields(col)
	if len(parts) != 2 {
		return ""
	}
	switch unit := strings.ToUpper(parts[1]); {
	case strings.HasPrefix(unit, "MO"):
		return parts[0] + "M"
	case strings.HasPrefix(unit, "Y"):
		return parts[0] + "Y"
	}
	return ""
}

// parseCurves parses one year of the CSV feed into curves ascending by date.
// Empty or "N/A" cells (tenors not yet published on that day) are left out.
func parseCurves(curve, content string) ([]*banexg.YieldCurve, *errs.Error) {
	records, err := csv.NewReader(strings.NewReader(content)).ReadAll()
	if err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	if len(records) == 0 {
		return nil, nil
	}
	tenors := make([]string, len(records[0]))
	for i, col := range records[0][1:] {
		tenors[i+1] = tenorKey(col)
	}
	var res []*banexg.YieldCurve
	for _, rec := range records[1:] {
		ts, err_ := parseDay("01/02/2006", rec[0])
		if err_ != nil {
			return nil, errs.NewMsg(errs.CodeInvalidData, "bad date in treasury rates: %q", rec[0])
		}
		item := &banexg.YieldCurve{Curve: curve, Time: ts, Yields: make(map[string]float64)}
		for i := 1; i < len(rec) && i < len(tenors); i++ {
			if v, ok := pctToRatio(strings.TrimSpace(rec[i])); ok && tenors[i] != "" {
				item.Yields[tenors[i]] = v
			}
		}
		if len(item.Yields) > 0 {
			res = append(res, item)
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	return res, nil
}

// firstRatesYear is the first year of the daily par yield curve feed.
const firstRatesYear = 1990

func (e *USTreasury) fetchYear(curve string, year int) ([]*banexg.YieldCurve, *errs.Error) {
	content, err := e.CallApi("FetchYieldCurves", MethodTreasuryRate, map[string]interface{}{
		"year": year, "type": curveTypes[curve], "field_tdr_date_value": year, "_format": "csv",
	})
	if err != nil {
		if err.Code == errs.CodeDataNotFound { // the feed answers 404 for years without data
			return nil, nil
		}
		return nil, err
	}
	return parseCurves(curve, content)
}

// FetchYieldCurves returns daily curves ascending by date. curve is "par" (default) or "real".
// With since > 0 it returns curves from that day on (at most limit when limit > 0); with
// since <= 0 it returns the latest limit curves (30 when limit <= 0).
func (e *USTreasury) FetchYieldCurves(curve string, since int64, limit int, params map[string]interface{}) ([]*banexg.YieldCurve, *errs.Error) {
	if curve == "" {
		curve = CurvePar
	}
	if _, ok := curveTypes[curve]; !ok {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "unknown yield curve %q, supported: par, real", curve)
	}
	nowYear := time.UnixMilli(e.MilliSeconds()).UTC().Year()
	var res []*banexg.YieldCurve
	if since > 0 {
		for y := time.UnixMilli(since).UTC().Year(); y <= nowYear && (limit <= 0 || len(res) < limit); y++ {
			items, err := e.fetchYear(curve, y)
			if err != nil {
				return nil, err
			}
			for _, it := range items {
				if it.Time >= since {
					res = append(res, it)
				}
			}
		}
		if limit > 0 && len(res) > limit {
			res = res[:limit]
		}
		return res, nil
	}
	if limit <= 0 {
		limit = 30
	}
	for y := nowYear; y >= firstRatesYear && len(res) < limit; y-- {
		items, err := e.fetchYear(curve, y)
		if err != nil {
			return nil, err
		}
		res = append(items, res...)
	}
	if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}

/*
**************************   FRED series   **************************
 */

// parseFredObs converts FRED observations to klines (O=H=L=C=value). FRED encodes
// missing values as ".", those observations are skipped. Result is ascending by date.
func parseFredObs(content string) ([]*banexg.Kline, *errs.Error) {
	var rsp struct {
		Observations []struct {
			Date  string `json:"date"`
			Value string `json:"value"`
		} `json:"observations"`
	}
	if err := json.Unmarshal([]byte(content), &rsp); err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	res := make([]*banexg.Kline, 0, len(rsp.Observations))
	for _, ob := range rsp.Observations {
		v, err := strconv.ParseFloat(ob.Value, 64)
		if err != nil {
			continue
		}
		ts, err := parseDay(treasuryDay, ob.Date)
		if err != nil {
			return nil, errs.NewMsg(errs.CodeInvalidData, "bad FRED date: %q", ob.Date)
		}
		res = append(res, &banexg.Kline{Time: ts, Open: v, High: v, Low: v, Close: v})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	return res, nil
}

// FetchOHLCV returns a FRED series (symbol is the series id, e.g. DGS10, SOFR) as klines with
// O=H=L=C=value and zero volume, at the series' native frequency. timeframe must be "1d" or empty.
// With since <= 0 and limit > 0 the latest limit observations are returned. Extra params
// (units, frequency, aggregation_method, realtime_start ...) are passed to FRED. Missing values
// (".") are dropped after the limit is applied, so fewer than limit rows may come back.
func (e *USTreasury) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	if timeframe != "" { // FRED series come at their native frequency
		if _, err := e.TimeFrame(timeframe); err != nil {
			return nil, err
		}
	}
	args := utils.SafeParams(params)
	args["series_id"] = symbol
	args["file_type"] = "json"
	if since > 0 {
		args["observation_start"] = fmtDay(since)
	}
	if limit > 0 {
		args["limit"] = limit
		if since <= 0 {
			args["sort_order"] = "desc"
		}
	}
	content, err := e.CallApi("FetchOHLCV", MethodFredObs, args)
	if err != nil {
		return nil, err
	}
	return parseFredObs(content)
}

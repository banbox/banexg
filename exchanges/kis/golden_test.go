package kis

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// TestGoldenRequests pins the requests on the wire: headers with their exact (lower case) names, query and body.
func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec"})
	if err != nil {
		t.Fatal(err)
	}
	exg.tokens.Store("default", tokenInfo{token: "tok", expire: 1 << 62})
	cases := []struct {
		method string
		params map[string]interface{}
	}{
		{MethodToken, map[string]interface{}{banexg.ParamAccount: "default"}},
		{MethodApproval, nil},
		{MethodPrice, map[string]interface{}{"tr_id": trPrice, "FID_INPUT_ISCD": "005930", "FID_COND_MRKT_DIV_CODE": "J"}},
		{MethodDailyCcld, map[string]interface{}{"tr_id": trCcldInner, "tr_cont": "N", "PDNO": ""}},
		{MethodOrder, map[string]interface{}{"tr_id": trBuy, "CANO": "12345678", "ORD_QTY": "1"}},
	}
	var got []string
	for _, c := range cases {
		api := *exg.Apis[c.method]
		api.Url = exg.GetHost(api.Host) + "/" + api.Path
		req := exg.Sign(&api, utils.SafeParams(c.params))
		if req.Error != nil {
			t.Fatalf("%s: %v", c.method, req.Error)
		}
		var head []string
		for k, v := range req.Headers {
			head = append(head, k+"="+strings.Join(v, ","))
		}
		slices.Sort(head)
		body := req.Body
		if body != "" {
			var v interface{}
			if err := json.Unmarshal([]byte(body), &v); err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(v)
			body = string(data)
		}
		got = append(got, fmt.Sprintf("%s %s [%s] %s private=%v risky=%v", req.Method, req.Url, strings.Join(head, " "), body, req.Private, api.Risky))
	}
	want := []string{
		`POST https://openapi.koreainvestment.com:9443/oauth2/tokenP [Content-Type=application/json; charset=UTF-8] {"appkey":"key","appsecret":"sec","grant_type":"client_credentials"} private=false risky=false`,
		`POST https://openapi.koreainvestment.com:9443/oauth2/Approval [Content-Type=application/json; charset=UTF-8] {"appkey":"key","grant_type":"client_credentials","secretkey":"sec"} private=false risky=false`,
		`GET https://openapi.koreainvestment.com:9443/uapi/domestic-stock/v1/quotations/inquire-price?FID_COND_MRKT_DIV_CODE=J&FID_INPUT_ISCD=005930 [Content-Type=application/json; charset=UTF-8 appkey=key appsecret=sec authorization=Bearer tok custtype=P tr_cont= tr_id=FHKST01010100]  private=true risky=false`,
		`GET https://openapi.koreainvestment.com:9443/uapi/domestic-stock/v1/trading/inquire-daily-ccld?PDNO= [Content-Type=application/json; charset=UTF-8 appkey=key appsecret=sec authorization=Bearer tok custtype=P tr_cont=N tr_id=TTTC0081R]  private=true risky=false`,
		`POST https://openapi.koreainvestment.com:9443/uapi/domestic-stock/v1/trading/order-cash [Content-Type=application/json; charset=UTF-8 appkey=key appsecret=sec authorization=Bearer tok custtype=P tr_cont= tr_id=TTTC0012U] {"CANO":"12345678","ORD_QTY":"1"} private=true risky=true`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}

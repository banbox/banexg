package banexg

import (
	"testing"

	"github.com/bytedance/sonic"
)

func TestSonicInfoRoundTrip(t *testing.T) {
	m := &Market{ID: "x", Info: NewInfo([]byte(`{"a":1}`)), Ext: 5}
	b, err := sonic.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var out Market
	if err = sonic.Unmarshal(b, &out); err != nil || out.Info.Get("a") != float64(1) || out.Ext != nil {
		t.Fatalf("%s %v %v", b, out.Info, err)
	}
}

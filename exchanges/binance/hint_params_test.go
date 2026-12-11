package binance

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestMarkPriceSuffix(t *testing.T) {
	for _, c := range []struct {
		args map[string]interface{}
		want string
		bad  bool
	}{
		{map[string]interface{}{}, "", false},
		{map[string]interface{}{ParamInterval: "1s"}, "@1s", false},
		{map[string]interface{}{banexg.ParamUpdateSpeed: 1000}, "@1s", false},
		{map[string]interface{}{banexg.ParamUpdateSpeed: 250.0}, "@1s", false},
		{map[string]interface{}{banexg.ParamUpdateSpeed: 3000}, "", false},
		{map[string]interface{}{banexg.ParamUpdateSpeed: 0}, "", false},
		{map[string]interface{}{ParamInterval: "5s"}, "", true},
	} {
		got, err := markPriceSuffix(c.args)
		if got != c.want || (err != nil) != c.bad || len(c.args) != 0 {
			t.Fatalf("%v: got %q err %v, left %v", c.want, got, err, c.args)
		}
	}
}

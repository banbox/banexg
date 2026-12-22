package banexg

import "testing"

func TestParseServerTime(t *testing.T) {
	cases := []struct {
		body string
		path []string
		want int64
	}{
		{`{"data":[{"ts":"1797962000123"}]}`, []string{"data", "0", "ts"}, 1797962000123},
		{`{"serverTime":1797962000123}`, []string{"serverTime"}, 1797962000123},
		{`{"result":{"unixtime":1797962000}}`, []string{"result", "unixtime"}, 1797962000500},
		{`{"epoch":1797962000.25}`, []string{"epoch"}, 1797962000250},
		{`1797962000123`, nil, 1797962000123},
	}
	for _, c := range cases {
		got, err := parseServerTime(c.body, c.path)
		if err != nil || got != c.want {
			t.Errorf("%s: got %d (%v) want %d", c.body, got, err, c.want)
		}
	}
	for _, body := range []string{`{}`, `{"data":[]}`, `{"data":[{"ts":""}]}`} {
		if _, err := parseServerTime(body, []string{"data", "0", "ts"}); err == nil {
			t.Errorf("%s: accepted", body)
		}
	}
}

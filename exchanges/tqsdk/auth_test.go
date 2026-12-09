package tqsdk

import "testing"

func TestAuth(t *testing.T) {
	f := newFakeDiff(t)
	e := f.exchange(t, nil)
	tk, err := e.accessToken("default")
	if err != nil || !tk.has("futr") || tk.sub != "user-1" {
		t.Fatalf("token %+v %v", tk, err)
	}
	if again, _ := e.accessToken("default"); again != tk {
		t.Fatal("token should be cached until near expiry")
	}
	bad := newFakeDiff(t).exchange(t, map[string]interface{}{"ApiSecret": "wrong"})
	if _, err := bad.accessToken("default"); err == nil {
		t.Fatal("wrong password must fail")
	}
	if _, err := parseToken("a.b.c"); err == nil {
		t.Fatal("malformed jwt must fail")
	}
}

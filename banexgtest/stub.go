package banexgtest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Req is one request received by a Stub.
type Req struct {
	Method, Path, Query, Body string
	Header                    http.Header
}

// Reply is a canned response; a zero Status means 200. It is an unnamed struct so that tests can write {200, body}
// without tripping the vet check on unkeyed fields of imported structs.
type Reply = struct {
	Status int
	Body   string
}

// OK is a 200 reply.
func OK(body string) Reply { return Reply{200, body} }

// Routes maps "METHOD /path" to a reply.
type Routes map[string]Reply

// Handler answers one request.
type Handler func(r *Req) Reply

// Table answers from the first of tables that has "METHOD /path" (the request path minus prefix), else notFound.
// Put the per-test overrides first and the adapter's baseline last.
func Table(prefix string, notFound Reply, tables ...Routes) Handler {
	return func(r *Req) Reply {
		key := r.Method + " " + strings.TrimPrefix(r.Path, prefix)
		for _, tb := range tables {
			if v, ok := tb[key]; ok {
				return v
			}
		}
		return notFound
	}
}

// Stub is an httptest server that records every request and answers through a Handler.
type Stub struct {
	URL  string
	t    testing.TB
	mu   sync.Mutex
	reqs []Req
}

// NewStub starts the server and closes it when the test ends.
func NewStub(t testing.TB, h Handler) *Stub {
	t.Helper()
	s := &Stub{t: t}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req := Req{r.Method, r.URL.Path, r.URL.RawQuery, string(body), r.Header.Clone()}
		s.mu.Lock()
		s.reqs = append(s.reqs, req)
		s.mu.Unlock()
		rep := h(&req)
		if rep.Status == 0 {
			rep.Status = 200
		}
		w.WriteHeader(rep.Status)
		_, _ = w.Write([]byte(rep.Body))
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Reqs returns a copy of the requests received so far.
func (s *Stub) Reqs() []Req {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Req(nil), s.reqs...)
}

// Log returns the live request slice, for tests that index it directly; read it only after the client call returned.
func (s *Stub) Log() *[]Req { return &s.reqs }

// Last returns the latest request with the method and path (empty matches any), failing the test when there is none.
func (s *Stub) Last(method, path string) Req {
	s.t.Helper()
	reqs := s.Reqs()
	for i := len(reqs) - 1; i >= 0; i-- {
		if r := reqs[i]; (method == "" || r.Method == method) && (path == "" || r.Path == path) {
			return r
		}
	}
	s.t.Fatalf("no %s %s request recorded", method, path)
	return Req{}
}

package banexgtest

import (
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/banbox/banexg"
)

// Offline tests must not reach a venue. Unless live tests are on (BANEXG_LIVE=1 or OKX_LIVE=1), importing this
// package:
//   - stops exchanges from reading the venue clock unless they ask for it (OptTimeSync true);
//   - crashes the test binary on a request to, or a name lookup of, anything but loopback, so that the test that
//     tried fails even when it ignores the error. The goroutine dump names the test.
//
// Every test directory has to import this package (TestEveryTestDirIsHermetic).
func init() {
	if os.Getenv("BANEXG_LIVE") == "1" || os.Getenv("OKX_LIVE") == "1" {
		return
	}
	banexg.DefaultTimeSync = false
	// requests and websocket dials that go through the global proxy; also keeps a system or env proxy (which
	// would look like a loopback connection) from being picked up
	banexg.SetProxyFunc(refuseRemote)
	// everything else: raw dials and clients with the proxy disabled
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return &lookupTrap{}, nil
	}}
}

func isLoopbackHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return strings.EqualFold(host, "localhost")
}

func refuseRemote(req *http.Request) (*url.URL, error) {
	if req != nil && !isLoopbackHost(req.URL.Hostname()) {
		refuse(req.Method + " " + req.URL.Scheme + "://" + req.URL.Host + req.URL.Path)
	}
	return nil, nil
}

// refuse panics on a new goroutine so that no recover can swallow it.
func refuse(what string) {
	debug.SetTraceback("all")
	stack := string(debug.Stack())
	go panic("banexgtest: offline test tried to leave loopback: " + what + "\n" + stack)
	select {}
}

type dnsHeader struct{ ID, Flags, Questions, Answers, Authorities, Additionals uint16 }

// lookupTrap stands in for the DNS server connection; the first query written to it names the host.
type lookupTrap struct{ net.Conn }

func (lookupTrap) SetDeadline(time.Time) error { return nil }
func (lookupTrap) Close() error                { return nil }

// Write receives a length-prefixed DNS query (the framing of a stream connection): 2 bytes of length, a 12 byte
// header, then the name as length-prefixed labels.
func (lookupTrap) Write(b []byte) (int, error) {
	var labels []string
	for i := 2 + int(binary.Size(dnsHeader{})); i < len(b) && b[i] != 0 && i+1+int(b[i]) <= len(b); i += 1 + int(b[i]) {
		labels = append(labels, string(b[i+1:i+1+int(b[i])]))
	}
	refuse("DNS lookup of " + strings.Join(labels, "."))
	return len(b), nil
}

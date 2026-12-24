package banexg

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// globalProxy holds the process-wide HTTP proxy function set via SetProxy.
// It is applied by NewHttpClient and as a fallback in Exchange.Init.
var globalProxy func(*http.Request) (*url.URL, error)

// systemProxyURL reads the OS proxy once per process: the lookup runs a helper command (about 0.4s on macOS)
// and every exchange instance calls SetProxy on Init.
var systemProxyURL = sync.OnceValue(func() string {
	prx, err := utils.GetSystemProxy()
	if err != nil {
		log.Error("GetSystemProxy fail, skip", zap.Error(err))
	} else if prx != nil {
		return fmt.Sprintf("%s://%s:%s", prx.Protocol, prx.Host, prx.Port)
	}
	return ""
})

// SetProxy sets a process-wide HTTP proxy.  It also patches
// http.DefaultTransport so that any code using http.Get / http.DefaultClient
// automatically goes through the proxy.
//   - "no"    : explicitly disable proxy
//   - ""      : if globalProxy is already set, keep it; otherwise try
//     HTTPS_PROXY / HTTP_PROXY env, then system proxy
//   - other   : use as proxy URL
func SetProxy(proxyUrl string) *errs.Error {
	if proxyUrl == "no" {
		globalProxy = nil
		if t, ok := http.DefaultTransport.(*http.Transport); ok {
			t.Proxy = http.ProxyFromEnvironment
		}
		return nil
	}
	if proxyUrl == "" {
		if globalProxy != nil {
			return nil
		}
		// 尝试从环境变量和系统代理中解析
		proxyUrl = utils.GetSystemEnvProxy()
		if proxyUrl == "" {
			proxyUrl = systemProxyURL()
		}
		if proxyUrl == "" {
			return nil
		}
	}
	parsed, err := url.Parse(proxyUrl)
	if err != nil {
		return errs.New(errs.CodeParamInvalid, err)
	}
	globalProxy = http.ProxyURL(parsed)
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.Proxy = globalProxy
	}
	return nil
}

// SetProxyFunc installs f as the process-wide proxy selector, like SetProxy with a fixed URL. It sees the URL of
// every request sent through the global proxy, so tests can use it to refuse hosts. f must accept a nil request.
func SetProxyFunc(f func(*http.Request) (*url.URL, error)) {
	globalProxy = f
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.Proxy = f
	}
}

// GetProxy returns the current global proxy URL string, or empty if not set.
func GetProxy() string {
	if globalProxy == nil {
		return ""
	}
	u, err := globalProxy(nil)
	if err != nil || u == nil {
		return ""
	}
	return u.String()
}

// NewHttpClient creates an *http.Client that inherits the global proxy set
// via SetProxy.  Callers may further customise the returned client.
func NewHttpClient() *http.Client {
	client := &http.Client{}
	if globalProxy != nil {
		client.Transport = &http.Transport{Proxy: globalProxy}
	}
	return client
}

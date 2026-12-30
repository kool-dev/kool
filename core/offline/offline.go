// Package offline keeps the tests offline: importing it, from a _test.go
// file only, makes any real request to Kool.dev's production host panic
// before anything is sent.
//
// It hooks http.DefaultTransport, which every HTTP client in this repository
// uses, rather than the API's base URL: tests set that to the production
// address on purpose, and may, as long as no request leaves.
//
//	import _ "kool-dev/kool/core/offline"
package offline

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// productionHost is the host no test may reach, subdomains included
const productionHost = "kool.dev"

func init() {
	guard(http.DefaultTransport.(*http.Transport))
}

// guard makes transport refuse the production host. A transport picks its
// proxy from the request before it connects anywhere, on the goroutine that
// makes the request: the one place that sees the request's own host even
// behind a proxy. A panic, not an error: a test that expects some error
// would otherwise pass.
func guard(transport *http.Transport) {
	proxy := transport.Proxy

	transport.Proxy = func(request *http.Request) (*url.URL, error) {
		if isProduction(request.URL.Hostname()) {
			panic(fmt.Sprintf(
				"this test tried to reach production (%s %s://%s%s): tests must stay offline, use an httptest server or a fake",
				request.Method, request.URL.Scheme, request.URL.Host, request.URL.Path,
			))
		}

		if proxy == nil {
			return nil, nil
		}

		return proxy(request)
	}
}

func isProduction(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")

	return host == productionHost || strings.HasSuffix(host, "."+productionHost)
}

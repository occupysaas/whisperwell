package outbound

import (
	"errors"
	"net/http"
	"net/netip"
	"time"
)

// ErrClosed means that the server doesn't open an address.
var ErrClosed = errors.New("outbound: the server doesn't open this address")

// Client sends to the internet and to the listed sites, and nowhere else. It follows no redirects.
func (s Sites) Client(timeout time.Duration) *http.Client {
	listed := Transport(func(netip.AddrPort) error { return nil })
	internet := Transport(func(to netip.AddrPort) error {
		if !(Networks{}).Allows(to.Addr()) {
			return ErrClosed
		}
		return nil
	})
	return &http.Client{
		Timeout: timeout,
		Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			if s.Has(r.URL) {
				return listed.RoundTrip(r)
			}
			return internet.RoundTrip(r)
		}),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

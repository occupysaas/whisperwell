package auth

import (
	"net/http"
	"net/netip"
	"testing"
)

func TestNetwork(t *testing.T) {
	s := &Service{Proxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/64")}}
	for _, c := range []struct {
		name, remote string
		forwarded    []string
		want         string
	}{
		{"direct", "203.0.113.7:4000", nil, "203.0.113.7"},
		{"direct over IPv6", "[2001:db8:1:2:3::4]:4000", nil, "2001:db8:1:2::/64"},
		{"IPv4 written as IPv6", "[::ffff:203.0.113.7]:4000", nil, "203.0.113.7"},
		{"a header that anyone can send", "203.0.113.7:4000", []string{"198.51.100.1"}, "203.0.113.7"},
		{"a proxy", "10.1.1.1:4000", []string{"203.0.113.7"}, "203.0.113.7"},
		{"a proxy over IPv6", "[fd00::1]:4000", []string{"2001:db8::1"}, "2001:db8::/64"},
		{"something made up before the proxy's address", "10.1.1.1:4000", []string{"198.51.100.1, 203.0.113.7"}, "203.0.113.7"},
		{"made up in a header of its own", "10.1.1.1:4000", []string{"198.51.100.1", "203.0.113.7"}, "203.0.113.7"},
		{"two proxies", "10.1.1.1:4000", []string{"203.0.113.7, 10.2.2.2"}, "203.0.113.7"},
		{"someone inside", "10.1.1.1:4000", nil, ""},
		{"nonsense", "10.1.1.1:4000", []string{"unknown"}, ""},
		{"an unnamed proxy", "192.168.1.1:4000", []string{"203.0.113.7"}, ""},
		{"a private network without a proxy", "192.168.1.1:4000", nil, "192.168.1.1"},
	} {
		r := &http.Request{RemoteAddr: c.remote, Header: http.Header{"X-Forwarded-For": c.forwarded}}
		if got := s.network(r); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

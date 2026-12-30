// Package outbound connects to addresses that people chose, without letting them
// reach the network that the server is in.
package outbound

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

func prefixes(list ...string) (all []netip.Prefix) {
	for _, s := range list {
		all = append(all, netip.MustParsePrefix(s))
	}
	return all
}

// These ranges look public to net/netip, but aren't.
var special = prefixes(
	"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
	"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
)

// Everything else in IPv6 is local, reserved or stands for an IPv4 address.
var global = netip.MustParsePrefix("2000::/3")

func within(all []netip.Prefix, ip netip.Addr) bool {
	for _, p := range all {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Public says whether ip belongs to the internet and not to a local network.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && ip.Zone() == "" && (ip.Is4() || global.Contains(ip)) && !within(special, ip)
}

// Transport connects only where check has no objection. It asks about the
// address that it is about to connect to, because a name can lead anywhere.
func Transport(check func(netip.AddrPort) error) *http.Transport {
	dialer := net.Dialer{Timeout: 3 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		to, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		return check(to)
	}}
	return &http.Transport{
		DialContext:            dialer.DialContext,
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    3 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		MaxIdleConns:           20,
		IdleConnTimeout:        time.Minute,
	}
}

// Networks are those that whoever runs the server opened, besides the internet.
type Networks []netip.Prefix

// ReadNetworks reads a list such as 10.0.0.0/8,fd00:1::/64.
func ReadNetworks(text string) (n Networks, err error) {
	for part := range strings.SplitSeq(text, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil || p.Addr().Is4In6() || p != p.Masked() {
			return nil, fmt.Errorf("%q is not a network such as 10.0.0.0/8", part)
		}
		n = append(n, p)
	}
	return n, nil
}

// Whoever reaches these can get the credentials of the machine at many cloud
// providers. A large network that happens to contain one doesn't open it.
var metadata = prefixes("64:ff9b::/96", "64:ff9b:1::/48", "169.254.0.0/16", "fe80::/10", "100.100.100.200/32", "168.63.129.16/32", "fd00:ec2::254/128")

// Listed says whether one of the networks opens ip.
func (n Networks) Listed(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range n {
		if !p.Contains(ip) {
			continue
		}
		open := true
		for _, m := range metadata {
			if m.Contains(ip) && !(m.Bits() <= p.Bits() && m.Contains(p.Addr())) {
				open = false
			}
		}
		if open {
			return true
		}
	}
	return false
}

// Allows says whether ip is public or listed.
func (n Networks) Allows(ip netip.Addr) bool {
	return n.Listed(ip) || Public(ip) && !within(metadata, ip.Unmap())
}

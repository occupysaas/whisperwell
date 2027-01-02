package outbound

import (
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// Sites are those that whoever runs the server opened, also in a local network.
type Sites []string

// ReadSites reads a list of sites such as https://issues.example.com,http://10.0.0.5:8080.
func ReadSites(text string) (sites Sites, err error) {
	for part := range strings.SplitSeq(text, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		u, err := url.Parse(part)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("%q is not a site such as https://issues.example.com", part)
		}
		sites = append(sites, Site(u))
	}
	return sites, nil
}

// Has says whether an address belongs to one of them.
func (s Sites) Has(u *url.URL) bool { return slices.Contains(s, Site(u)) }

// Site is the site of an address, always written the same way.
func Site(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return u.Scheme + "://" + strings.TrimSuffix(strings.ToLower(u.Hostname()), ".") + ":" + port
}

// Post says whether the server may send what people wrote to an address: over HTTPS to the
// internet, or to one of the sites. Where a name leads is only known at the connection.
func (s Sites) Post(address string) (*url.URL, bool) {
	u, err := url.Parse(address)
	if err != nil || len(address) > 2000 || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, false
	}
	if s.Has(u) {
		return u, true
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !(Networks{}).Allows(ip) {
		return nil, false
	}
	return u, u.Scheme == "https"
}

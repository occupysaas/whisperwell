package auth

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// mainProvider is the ID of the provider in the settings without an ID in their
// names. Servers from before there could be several refer to it in the database.
const mainProvider = "main"

// OIDCConfig is what whoever runs the server says about one provider.
type OIDCConfig struct {
	// ID is what the settings in the database call the provider.
	ID                                   string
	Issuer, ClientID, ClientSecret, Name string
	// GroupsClaim names the claim with someone's groups, "groups" if it's empty.
	// A dot goes into a claim: see findClaim.
	GroupsClaim string
	// Scopes are asked for on top of the usual ones, separated by spaces.
	Scopes string
	// SignOut is "true" if signing out here goes on to the provider.
	SignOut string
}

const (
	oidcPrefix = "WHISPERWELL_OIDC_"
	oidcList   = oidcPrefix + "PROVIDERS"
)

// An ID has no underscore, so two of them can't share a variable.
var providerID = regexp.MustCompile(`^[a-z][a-z0-9]{0,29}$`)

// variable names one of the provider's settings, such as WHISPERWELL_OIDC_PARTNERS_NAME.
func (c OIDCConfig) variable(name string) string {
	if c.ID == mainProvider {
		return oidcPrefix + name
	}
	return oidcPrefix + strings.ToUpper(c.ID) + "_" + name
}

func (c *OIDCConfig) values() map[string]*string {
	return map[string]*string{
		"ISSUER": &c.Issuer, "CLIENT_ID": &c.ClientID, "CLIENT_SECRET": &c.ClientSecret,
		"NAME": &c.Name, "GROUPS_CLAIM": &c.GroupsClaim, "SCOPES": &c.Scopes, "SIGN_OUT": &c.SignOut,
	}
}

// ReadOIDC finds the providers in the environment: the one without an ID first,
// then the others as WHISPERWELL_OIDC_PROVIDERS lists them. Its errors never contain
// a value, because someone may have mixed up a secret with something else.
func ReadOIDC(environ []string) ([]OIDCConfig, error) {
	left := map[string]string{}
	for _, entry := range environ {
		if name, value, _ := strings.Cut(entry, "="); strings.HasPrefix(name, oidcPrefix) && value != "" {
			left[name] = value
		}
	}
	ids := []string{mainProvider}
	for _, id := range strings.FieldsFunc(left[oidcList], func(r rune) bool { return r == ',' || r == ' ' }) {
		if !providerID.MatchString(id) {
			return nil, errors.New(oidcList + " must list IDs such as partners, each with 1 to 30 lower-case letters and digits, starting with a letter")
		}
		if slices.Contains(ids, id) {
			return nil, errors.New(oidcList + " must list each ID once, without main, which is the provider in WHISPERWELL_OIDC_ISSUER")
		}
		ids = append(ids, id)
	}
	delete(left, oidcList)

	var all []OIDCConfig
	for _, id := range ids {
		c := OIDCConfig{ID: id}
		for name, value := range c.values() {
			*value = left[c.variable(name)]
			delete(left, c.variable(name))
		}
		if c != (OIDCConfig{ID: mainProvider}) {
			all = append(all, c)
		}
	}
	// A misspelled name would otherwise go unnoticed, for example of a secret.
	for name := range left {
		known := false
		for setting := range (&OIDCConfig{}).values() {
			known = known || strings.HasSuffix(name, "_"+setting)
		}
		for _, id := range ids[1:] {
			known = known || strings.HasPrefix(name, OIDCConfig{ID: id}.variable(""))
		}
		if known {
			return nil, fmt.Errorf("%s belongs to no provider: check its spelling, and the IDs in %s", name, oidcList)
		}
	}
	return all, nil
}

// checkOIDC refuses incomplete providers and fills in what may be left out.
func checkOIDC(all []OIDCConfig, origin string) ([]OIDCConfig, error) {
	all = slices.Clone(all)
	for i := range all {
		c := &all[i]
		if c.ID == "" {
			c.ID = mainProvider
		}
		if c.Issuer == "" || strings.TrimSpace(c.ClientID) == "" {
			return nil, fmt.Errorf("set both %s and %s for OpenID Connect", c.variable("ISSUER"), c.variable("CLIENT_ID"))
		}
		if origin == "" {
			return nil, errors.New("set WHISPERWELL_URL for OpenID Connect")
		}
		if !secureEndpoint(c.Issuer) || strings.Contains(c.Issuer, "?") {
			return nil, errors.New(c.variable("ISSUER") + " must be an HTTPS issuer URL without query or fragment (HTTP allowed on loopback)")
		}
		if strings.TrimSpace(c.Name) == "" {
			if c.ID != mainProvider {
				return nil, errors.New("set " + c.variable("NAME") + ", which people see on the sign-in page")
			}
			c.Name = "single sign-on"
		}
		if c.GroupsClaim == "" {
			c.GroupsClaim = "groups"
		}
		if c.SignOut != "" && c.SignOut != "true" && c.SignOut != "false" {
			return nil, errors.New(c.variable("SIGN_OUT") + " must be true or false")
		}
		for _, other := range all[:i] {
			// Their people and links would be the same, whichever button was used.
			if c.Issuer == other.Issuer {
				return nil, fmt.Errorf("%s and %s must differ: list each issuer once", other.variable("ISSUER"), c.variable("ISSUER"))
			}
			if strings.EqualFold(strings.TrimSpace(c.Name), strings.TrimSpace(other.Name)) {
				return nil, fmt.Errorf("%s and %s must differ, or nobody can tell the buttons apart", other.variable("NAME"), c.variable("NAME"))
			}
		}
	}
	return all, nil
}

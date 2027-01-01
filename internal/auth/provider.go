package auth

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/occupysaas/whisperwell/internal/api"
	"golang.org/x/oauth2"
)

func secureEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}

// mayName says whether the provider may send this server to address. One on the internet can't
// send it, with its secrets, to other programs on this computer.
func (p *provider) mayName(address string) bool {
	return onThisComputer(p.Issuer) || !onThisComputer(address)
}

func onThisComputer(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return true
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host).IsLoopback() || net.ParseIP(host).IsUnspecified()
}

// openID signs people in through the providers.
type openID struct {
	accounts  *Service
	origin    string
	providers []*provider
}

type provider struct {
	OIDCConfig
	redirect string
	mu       sync.Mutex
	found    *endpoints
}

// endpoints is what the provider says about itself.
type endpoints struct {
	client                   oauth2.Config
	verifier, logoutVerifier *oidc.IDTokenVerifier
	// sendsIssuer promises the parameter iss in every callback (RFC 9207).
	sendsIssuer bool
	// userinfo and endSession are empty if the provider has none that can be used.
	userinfo, endSession string
}

// provider finds a provider by its ID. Without one, it is the first.
func (o *openID) provider(id string) *provider {
	for _, p := range o.providers {
		if id == "" || p.ID == id {
			return p
		}
	}
	return nil
}

// issuers lists the providers that work at the moment. Links to others stay in
// the database but let nobody in.
func (o *openID) issuers() []string {
	all := []string{}
	for _, p := range o.providers {
		all = append(all, p.Issuer)
	}
	return all
}

// namesOf says which providers these issuers are. One that is no longer set up only
// has its issuer left.
func (o *openID) namesOf(issuers []string) []string {
	all := []string{}
	for _, issuer := range issuers {
		name := issuer
		for _, p := range o.providers {
			if p.Issuer == issuer {
				name = p.Name
			}
		}
		all = append(all, name)
	}
	return all
}

// Bound key refreshes too, which can outlive the request that started them.
// A redirect must never forward a code or client secret to another endpoint.
var providerHTTP = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (p *provider) discover(ctx context.Context) (*endpoints, error) {
	// Time spent waiting for another discovery counts against this attempt.
	ctx, cancel := context.WithTimeout(ctx, providerHTTP.Timeout)
	defer cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.found != nil {
		return p.found, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	about, err := oidc.NewProvider(ctx, p.Issuer)
	if err != nil {
		return nil, err
	}
	endpoint := about.Endpoint()
	var metadata struct {
		Keys        string   `json:"jwks_uri"`
		Algorithms  []string `json:"id_token_signing_alg_values_supported"`
		SendsIssuer any      `json:"authorization_response_iss_parameter_supported"`
		EndSession  any      `json:"end_session_endpoint"`
	}
	if about.Claims(&metadata) != nil || !secureEndpoint(endpoint.AuthURL) || !secureEndpoint(endpoint.TokenURL) || !secureEndpoint(metadata.Keys) {
		return nil, errors.New("invalid provider endpoints")
	}
	if !p.mayName(endpoint.TokenURL) || !p.mayName(metadata.Keys) {
		return nil, errors.New("the provider names an endpoint on this computer")
	}
	var algorithms []string
	for _, alg := range metadata.Algorithms {
		switch alg {
		case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA":
			algorithms = append(algorithms, alg)
		}
	}
	if len(metadata.Algorithms) == 0 {
		algorithms = []string{"RS256"}
	}
	if len(algorithms) == 0 {
		return nil, errors.New("no supported signature algorithm")
	}
	if p.ClientSecret == "" {
		endpoint.AuthStyle = oauth2.AuthStyleInParams
	}
	scopes := []string{oidc.ScopeOpenID, "email", "profile"}
	for _, scope := range strings.Fields(p.Scopes) {
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	keys := oidc.ClientContext(context.Background(), providerHTTP)
	p.found = &endpoints{
		client: oauth2.Config{
			ClientID: p.ClientID, ClientSecret: p.ClientSecret,
			Endpoint: endpoint, RedirectURL: p.redirect,
			Scopes: scopes,
		},
		verifier: about.VerifierContext(keys, &oidc.Config{ClientID: p.ClientID, SupportedSigningAlgs: algorithms}),
		// A logout token can omit exp. Check its times separately.
		logoutVerifier: about.VerifierContext(keys, &oidc.Config{ClientID: p.ClientID, SupportedSigningAlgs: algorithms, SkipExpiryCheck: true}),
		sendsIssuer:    metadata.SendsIssuer == true,
	}
	// Signing in works without these two.
	if secureEndpoint(about.UserInfoEndpoint()) && p.mayName(about.UserInfoEndpoint()) {
		p.found.userinfo = about.UserInfoEndpoint()
	}
	if address, _ := metadata.EndSession.(string); secureEndpoint(address) {
		p.found.endSession = address
	}
	return p.found, nil
}

type providerLogin struct {
	issuer, subject, sid string
	started              time.Time
}

type identity struct {
	providerLogin
	email, name string
	verified    bool
	groups      []string // nil if the provider didn't say
	// groupsProblem is why groups is nil, if it is.
	groupsProblem api.ProviderSettingsGroupsProblem
}

func (p *endpoints) verify(ctx context.Context, raw, issuer, nonce, groupsClaim string) (*identity, error) {
	token, err := p.verifier.Verify(ctx, raw)
	if err != nil {
		return nil, err
	}
	// Verify checks signature, audience, expiry and issuer (with a Google alias).
	// Require the exact configured issuer and check nonce and authorized party here.
	var claims map[string]any
	if token.Claims(&claims) != nil || token.Issuer != issuer || token.Subject == "" || token.Nonce != nonce || !token.Expiry.After(time.Now()) {
		return nil, errors.New("invalid ID token claims")
	}
	if azp, present := claims["azp"]; (present || len(token.Audience) > 1) && azp != p.client.ClientID {
		return nil, errors.New("wrong authorized party")
	}
	email, _ := claims["email"].(string)
	name, _ := claims["name"].(string)
	sid, ok := optionalText(claims, "sid")
	if !ok || strings.ContainsRune(token.Subject, 0) {
		return nil, errors.New("invalid sign-in identity")
	}
	person := &identity{providerLogin: providerLogin{issuer: issuer, subject: token.Subject, sid: sid}, email: email, name: name, verified: claims["email_verified"] == true}
	person.readGroups(claims, groupsClaim)
	return person, nil
}

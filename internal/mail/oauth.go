package mail

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/smtp"
	"net/url"
	"slices"
	"sync"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// OAuth signs in to the mail server with an access token from a token endpoint
// (RFC 6749), instead of a password. Any setting makes it used.
type OAuth struct {
	// TokenURL is the token endpoint: https, except on this computer.
	TokenURL               string
	ClientID, ClientSecret string
	// Scopes asks for these scopes, when there are any.
	Scopes []string
	// RefreshToken, when set, gets tokens with the refresh token grant;
	// without it the client credentials grant is used.
	RefreshToken string
}

// set says whether any OAuth setting is there.
func (o OAuth) set() bool {
	return o.TokenURL != "" || o.ClientID != "" || o.ClientSecret != "" || o.RefreshToken != "" || len(o.Scopes) > 0
}

// checkOAuth says which setting to fix, in the style of New's other messages.
func checkOAuth(c Config) error {
	o := c.OAuth
	if c.Password != "" {
		return errors.New("set either WHISPERWELL_SMTP_PASSWORD or the WHISPERWELL_SMTP_OAUTH settings, not both")
	}
	if c.Username == "" {
		return errors.New("set WHISPERWELL_SMTP_USERNAME to the mailbox when WHISPERWELL_SMTP_OAUTH_TOKEN_URL is set")
	}
	if o.TokenURL == "" {
		return errors.New("set WHISPERWELL_SMTP_OAUTH_TOKEN_URL to the token endpoint, such as https://login.example.com/oauth/token")
	}
	if o.ClientID == "" || o.ClientSecret == "" {
		return errors.New("set both WHISPERWELL_SMTP_OAUTH_CLIENT_ID and WHISPERWELL_SMTP_OAUTH_CLIENT_SECRET")
	}
	u, err := url.Parse(o.TokenURL)
	if err != nil || u.Hostname() == "" || !secureURL(u) {
		return errors.New("WHISPERWELL_SMTP_OAUTH_TOKEN_URL must be an https address, except on this computer")
	}
	return nil
}

// secureURL says whether a token endpoint may get the client's secret: https
// anywhere, http only on this computer, like the rule for the password.
func secureURL(u *url.URL) bool {
	return u.Scheme == "https" || u.Scheme == "http" && isLocalhost(u.Hostname())
}

func isLocalhost(name string) bool {
	return name == "localhost" || name == "127.0.0.1" || name == "::1"
}

// tokens keeps the access token of this server process. Every message uses it
// until shortly before it ends; then a new one is asked for. It is safe for
// use by several goroutines.
type tokens struct {
	mu      sync.Mutex
	tok     *oauth2.Token
	conf    oauth2.Config             // the refresh token grant
	cred    *clientcredentials.Config // the client credentials grant
	refresh string                    // the refresh token in use
	logged  bool                      // said once that the environment's is out of date
}

func newTokens(o OAuth) *tokens {
	t := &tokens{refresh: o.RefreshToken}
	if o.RefreshToken != "" {
		t.conf = oauth2.Config{
			ClientID: o.ClientID, ClientSecret: o.ClientSecret,
			Endpoint: oauth2.Endpoint{TokenURL: o.TokenURL}, Scopes: o.Scopes,
		}
	} else {
		t.cred = &clientcredentials.Config{
			ClientID: o.ClientID, ClientSecret: o.ClientSecret, TokenURL: o.TokenURL, Scopes: o.Scopes,
		}
	}
	return t
}

// Token returns a usable access token: the one kept if it hasn't ended, or a new one.
func (t *tokens) Token(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tok != nil && t.tok.Valid() {
		return t.tok.AccessToken, nil
	}
	return t.renew(ctx)
}

// Fresh asks for a new access token even if the one kept hasn't ended.
func (t *tokens) Fresh(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.renew(ctx)
}

func (t *tokens) renew(ctx context.Context) (string, error) {
	var tok *oauth2.Token
	var err error
	if t.cred != nil {
		tok, err = t.cred.Token(ctx)
	} else {
		tok, err = t.conf.TokenSource(ctx, &oauth2.Token{RefreshToken: t.refresh}).Token()
	}
	if err != nil {
		return "", tokenError(err)
	}
	// A new refresh token can only be used for as long as this process lives:
	// it isn't stored anywhere.
	if t.refresh != "" && tok.RefreshToken != "" && tok.RefreshToken != t.refresh {
		t.refresh = tok.RefreshToken
		if !t.logged {
			t.logged = true
			slog.Warn("the refresh token in WHISPERWELL_SMTP_OAUTH_REFRESH_TOKEN is out of date: the token endpoint gave a new one, and Whisperwell uses it until the server stops")
		}
	}
	t.tok = tok
	return tok.AccessToken, nil
}

// tokenError says why there is no token, without any secret: what the endpoint
// said, or that it cannot be reached.
func tokenError(err error) error {
	var answer *oauth2.RetrieveError
	if errors.As(err, &answer) {
		said := answer.ErrorCode
		if said == "" {
			said = answer.Response.Status
		} else if answer.ErrorDescription != "" {
			said += ": " + answer.ErrorDescription
		}
		return fmt.Errorf("the token endpoint answered %s", said)
	}
	return fmt.Errorf("the token endpoint cannot be reached: %w", err)
}

// errTokenRefused means that the mail server refused the access token.
var errTokenRefused = errors.New("the mail server refused the token")

// oauthSignIn signs in to the mail server with the access token: OAUTHBEARER
// (RFC 7628) when the server offers it, XOAUTH2 otherwise.
type oauthSignIn struct {
	user, token string
	mech        string // the mechanism that Start chose
}

func (a *oauthSignIn) Start(server *smtp.ServerInfo) (string, []byte, error) {
	bearer := slices.Contains(server.Auth, "OAUTHBEARER")
	if !bearer && !slices.Contains(server.Auth, "XOAUTH2") {
		return "", nil, errors.New("the mail server offers neither OAUTHBEARER nor XOAUTH2")
	}
	if !server.TLS && !isLocalhost(server.Name) {
		return "", nil, errors.New("unencrypted connection")
	}
	if bearer {
		// The gs2 header names the mailbox to act as, then the token in one
		// kvpair; a final \x01 ends the message (RFC 7628, section 3.1).
		a.mech = "OAUTHBEARER"
		return "OAUTHBEARER", []byte("n,a=" + a.user + ",\x01auth=Bearer " + a.token + "\x01\x01"), nil
	}
	// XOAUTH2 is in no RFC: Google's and Microsoft's public developer
	// documentation describe its messages.
	a.mech = "XOAUTH2"
	return "XOAUTH2", []byte("user=" + a.user + "\x01auth=Bearer " + a.token + "\x01\x01"), nil
}

func (a *oauthSignIn) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil // the server took the token
	}
	if a.mech == "XOAUTH2" {
		// After the server's error challenge the client answers with an empty
		// message, and the server refuses.
		return []byte{}, nil
	}
	// RFC 7628, section 3.2.2: after the server's error challenge the client
	// sends a single \x01, and the server refuses.
	return []byte{1}, nil
}

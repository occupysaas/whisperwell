package auth

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	signedOutPath   = oidcPath + "/signed-out"
	signedOutCookie = "whisperwell_signed_out"
	signOutPatience = 2 * time.Second
)

// signOutAddress is where a browser goes on to after its session here has ended,
// to sign out at the provider where the session began (RP-Initiated Logout 1.0).
// It is empty if there is nothing to do there. Without an ID token, which isn't
// kept, the provider asks the person first.
func (o *openID) signOutAddress(w http.ResponseWriter, issuer string) string {
	var p *provider
	for _, each := range o.providers {
		if each.Issuer == issuer && each.SignOut == "true" {
			p = each
		}
	}
	if p == nil {
		return ""
	}
	// Nobody waits long to sign out because the provider is down.
	found := make(chan *endpoints, 1)
	go func() {
		about, _ := p.discover(oidc.ClientContext(context.Background(), providerHTTP))
		found <- about
	}()
	var about *endpoints
	select {
	case about = <-found:
	case <-time.After(signOutPatience):
	}
	if about == nil || about.endSession == "" {
		slog.Warn("Signed out of Whisperwell only: the provider can't be reached or has no end_session_endpoint with HTTPS", "provider", p.ID)
		return ""
	}
	address, err := url.Parse(about.endSession)
	if err != nil {
		return ""
	}
	state := newSecret()
	o.setSignedOutCookie(w, state, int(attemptLife.Seconds()))
	q := address.Query()
	q.Set("client_id", p.ClientID)
	q.Set("post_logout_redirect_uri", o.origin+signedOutPath)
	q.Set("state", state)
	address.RawQuery = q.Encode()
	return address.String()
}

// signedOut is where providers send people back to. It ends nothing, and only
// says so if this browser did sign out.
func (o *openID) signedOut(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	o.setSignedOutCookie(w, "", -1)
	page := "/sign-in"
	state := r.URL.Query()["state"]
	if cookie, err := r.Cookie(signedOutCookie); err == nil && len(state) == 1 && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state[0])) == 1 {
		page += "?signed-out"
	}
	http.Redirect(w, r, page, http.StatusFound)
	return nil
}

func (o *openID) setSignedOutCookie(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: signedOutCookie, Value: value, Path: signedOutPath, MaxAge: age,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(o.origin, "https://"),
	})
}

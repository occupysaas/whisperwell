package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

func TestGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := make(gate, 2)
		first, err := g.enter(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.enter(t.Context()); err != nil {
			t.Fatal(err)
		}
		// The third waits, and goes away after a while.
		began := time.Now()
		if _, err := g.enter(t.Context()); !errors.Is(err, errBusy) || time.Since(began) != longestQueue {
			t.Errorf("after %s: %v", time.Since(began), err)
		}
		// Or its turn comes.
		go func() {
			time.Sleep(time.Second)
			first()
		}()
		if _, err := g.enter(t.Context()); err != nil {
			t.Error(err)
		}
		gone, leave := context.WithCancel(t.Context())
		leave()
		if _, err := g.enter(gone); !errors.Is(err, context.Canceled) {
			t.Errorf("someone who left: %v", err)
		}
	})
}

func TestProviderNamesItsOwnAddresses(t *testing.T) {
	for _, c := range []struct {
		issuer, address string
		may             bool
	}{
		{"https://login.example.com", "https://login.example.com/token", true},
		{"https://login.example.com", "https://keys.example.net/keys", true},
		{"https://login.example.com", "http://127.0.0.1:9000/token", false},
		{"https://login.example.com", "https://localhost/token", false},
		{"https://login.example.com", "https://LOCALHOST./token", false},
		{"https://login.example.com", "http://[::1]/token", false},
		{"https://login.example.com", "https://0.0.0.0/token", false},
		{"http://127.0.0.1:9000", "http://127.0.0.1:9000/token", true},
		{"http://localhost:9000", "http://127.0.0.1:9000/token", true},
	} {
		if got := (&provider{OIDCConfig: OIDCConfig{Issuer: c.issuer}}).mayName(c.address); got != c.may {
			t.Errorf("%s may name %s: %t", c.issuer, c.address, got)
		}
	}
}

// What the security review promises, so that nobody raises it unnoticed.
func TestLimitsOfTheGate(t *testing.T) {
	if n := cap(hashing); n < 1 || n > 4 {
		t.Errorf("%d passwords are checked at once", n)
	}
	if longestQueue != 5*time.Second {
		t.Errorf("others wait %s", longestQueue)
	}
}

func TestSigningInWaitsForItsTurn(t *testing.T) {
	s := &Service{DB: storetest.New(t)}
	try := func(ctx context.Context) error {
		_, _, err := s.checkPassword(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "POST", "/", nil), "mei@example.com", "a wrong password")
		return err
	}
	for range cap(hashing) {
		hashing <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err := try(ctx)
	for range cap(hashing) {
		<-hashing
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("without a free place: %v", err)
	}
	if err := try(t.Context()); !errors.Is(err, ErrPassword) {
		t.Errorf("with one: %v", err)
	}
	if len(hashing) != 0 {
		t.Error("the place isn't given back")
	}
}

type answers func(*http.Request) (*http.Response, error)

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) { return a(r) }

func TestDiscoveryLeavesThisComputerAlone(t *testing.T) {
	const there, here = "https://login.example.com", "http://127.0.0.1:9000"
	for _, c := range []struct {
		token, keys, user string
		found             bool
		userinfo          string
	}{
		{there, there, there, true, there + "/user"},
		{here, there, there, false, ""},
		{there, here, there, false, ""},
		{there, there, here, true, ""},
	} {
		var asked []string
		client := &http.Client{Transport: answers(func(r *http.Request) (*http.Response, error) {
			asked = append(asked, r.URL.String())
			body := fmt.Sprintf(`{"issuer":"%s","authorization_endpoint":"%s/auth","token_endpoint":"%s/token","jwks_uri":"%s/keys","userinfo_endpoint":"%s/user"}`, there, there, c.token, c.keys, c.user)
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}
		p := &provider{OIDCConfig: OIDCConfig{Issuer: there, ClientID: "chat", ClientSecret: "secret"}}
		found, err := p.discover(oidc.ClientContext(t.Context(), client))
		if (err == nil) != c.found || (found != nil) != c.found || c.found && found.userinfo != c.userinfo {
			t.Errorf("%+v: %+v, %v", c, found, err)
		}
		if got := strings.Join(asked, " "); got != there+"/.well-known/openid-configuration" {
			t.Errorf("%+v asked %s", c, got)
		}
	}
}

func TestProviderCantRedirect(t *testing.T) {
	var asked int
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked++ }))
	defer elsewhere.Close()
	service := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusTemporaryRedirect))
	defer service.Close()
	res, err := providerHTTP.Post(service.URL, "application/x-www-form-urlencoded", strings.NewReader("client_secret=secret"))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusTemporaryRedirect || asked != 0 {
		t.Errorf("status %d, asked elsewhere %d times", res.StatusCode, asked)
	}
}

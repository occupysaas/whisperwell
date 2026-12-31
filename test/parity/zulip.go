package parity

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Zulip is a real one, started by zulip.sh.
type Zulip struct {
	port   string
	realms chan realm
	off    realm
}

type realm struct {
	Realm    string             `json:"realm"`
	Accounts map[string]Account `json:"accounts"`
}

// NewZulip creates this many organizations, one for each case that will run.
func NewZulip(ctx context.Context, script string, count int) (*Zulip, error) {
	command := exec.CommandContext(ctx, script, "realms", strconv.Itoa(count+1))
	command.Stderr = os.Stderr
	out, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("%s realms: %w", script, err)
	}
	var all []realm
	if err := json.Unmarshal(out, &all); err != nil {
		return nil, fmt.Errorf("%s realms: %w", script, err)
	}
	z := &Zulip{port: "18443", realms: make(chan realm, len(all))}
	if port := os.Getenv("PORT"); port != "" {
		z.port = port
	}
	if len(all) != count+1 {
		return nil, fmt.Errorf("expected %d organizations", count+1)
	}
	z.off = all[count]
	for _, r := range all[:count] {
		z.realms <- r
	}
	return z, nil
}

// Built is always true: Zulip has everything.
func (z *Zulip) Built(string) bool { return true }

// Start gives an organization that no case has used.
func (z *Zulip) Start(_ context.Context, passwordsOff bool) (*Organization, error) {
	r := z.off
	if !passwordsOff {
		select {
		case r = <-z.realms:
		default:
			return nil, fmt.Errorf("there are more cases than organizations")
		}
	}
	o := &Organization{URL: "https://" + r.Realm + ".parity.test", Realm: r.Realm, Accounts: r.Accounts}
	// The organizations' names are in no DNS, and the certificate is made up.
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // only this computer
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+z.port)
		},
	}
	o.Client = &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: noRedirect}
	o.SignIn = func(ctx context.Context, a Account) ([]*http.Cookie, error) { return z.signIn(ctx, o, a) }
	o.Close = transport.CloseIdleConnections
	return o, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

var csrfToken = regexp.MustCompile(`name="csrfmiddlewaretoken" value="([^"]+)"`)

// signIn fills in the form of the sign-in page.
func (z *Zulip) signIn(ctx context.Context, o *Organization, a Account) ([]*http.Cookie, error) {
	page, err := http.NewRequestWithContext(ctx, http.MethodGet, o.URL+"/login/", nil)
	if err != nil {
		return nil, err
	}
	res, err := o.Client.Do(page)
	if err != nil {
		return nil, err
	}
	html, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		return nil, err
	}
	token := csrfToken.FindSubmatch(html)
	if token == nil {
		return nil, fmt.Errorf("the sign-in page has no token (status %d)", res.StatusCode)
	}
	form := url.Values{"username": {a.Email}, "password": {Password}, "csrfmiddlewaretoken": {string(token[1])}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.URL+"/accounts/login/", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", o.URL+"/login/")
	for _, c := range res.Cookies() {
		req.AddCookie(c)
	}
	done, err := o.Client.Do(req)
	if err != nil {
		return nil, err
	}
	_ = done.Body.Close()
	if done.StatusCode != http.StatusFound {
		return nil, fmt.Errorf("signing in gave status %d", done.StatusCode)
	}
	return done.Cookies(), nil
}

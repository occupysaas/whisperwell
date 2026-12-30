package mailtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// TokenRequest is what a token endpoint got (RFC 6749, section 4).
type TokenRequest struct {
	Grant, ClientID, ClientSecret, RefreshToken, Scope string
}

// Tokens is a made-up token endpoint for tests. It answers "token-1",
// "token-2", and so on, to requests it accepts.
type Tokens struct {
	URL string

	srv *httptest.Server

	mu         sync.Mutex
	requests   []TokenRequest
	count      int
	expiresIn  int
	refuse     string
	fail       int
	newRefresh string
	values     []string
}

// NewTokens starts a token endpoint that ends with the test.
func NewTokens(t *testing.T) *Tokens {
	t.Helper()
	tk := &Tokens{expiresIn: 3600}
	tk.srv = httptest.NewServer(http.HandlerFunc(tk.answer))
	t.Cleanup(tk.srv.Close)
	tk.URL = tk.srv.URL + "/token"
	return tk
}

// Close makes the endpoint unreachable.
func (tk *Tokens) Close() { tk.srv.Close() }

// Requests returns what the endpoint got so far.
func (tk *Tokens) Requests() []TokenRequest {
	tk.mu.Lock()
	defer tk.mu.Unlock()
	return append([]TokenRequest(nil), tk.requests...)
}

// SetExpiresIn says how many seconds a token lives.
func (tk *Tokens) SetExpiresIn(seconds int) {
	tk.mu.Lock()
	defer tk.mu.Unlock()
	tk.expiresIn = seconds
}

// Refuse makes the endpoint answer 400 with RFC 6749's error code, or clears
// that when the code is empty.
func (tk *Tokens) Refuse(code string) {
	tk.mu.Lock()
	defer tk.mu.Unlock()
	tk.refuse = code
}

// Fail makes the endpoint answer with an HTTP status such as 500, or clears
// that when the status is 0.
func (tk *Tokens) Fail(status int) {
	tk.mu.Lock()
	defer tk.mu.Unlock()
	tk.fail = status
}

// ReplaceRefresh makes a refresh answer carry a new refresh token.
func (tk *Tokens) ReplaceRefresh(token string) {
	tk.mu.Lock()
	defer tk.mu.Unlock()
	tk.newRefresh = token
}

// Issue names the access tokens to hand out, in order; the last one repeats.
func (tk *Tokens) Issue(values ...string) {
	tk.mu.Lock()
	defer tk.mu.Unlock()
	tk.values = values
}

func (tk *Tokens) answer(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	req := TokenRequest{Grant: r.Form.Get("grant_type"), RefreshToken: r.Form.Get("refresh_token"), Scope: r.Form.Get("scope")}
	if id, secret, ok := r.BasicAuth(); ok {
		req.ClientID, req.ClientSecret = id, secret
	} else {
		req.ClientID, req.ClientSecret = r.Form.Get("client_id"), r.Form.Get("client_secret")
	}
	tk.mu.Lock()
	tk.requests = append(tk.requests, req)
	tk.count++
	n, expiresIn, refuse, fail, newRefresh := tk.count, tk.expiresIn, tk.refuse, tk.fail, tk.newRefresh
	value := fmt.Sprintf("token-%d", n)
	if len(tk.values) > 0 {
		value = tk.values[min(n, len(tk.values))-1]
	}
	tk.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case fail != 0:
		w.WriteHeader(fail)
		_, _ = w.Write([]byte("not now"))
	case refuse != "":
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": refuse})
	default:
		answer := map[string]any{"access_token": value, "token_type": "Bearer", "expires_in": expiresIn}
		if newRefresh != "" && req.Grant == "refresh_token" {
			answer["refresh_token"] = newRefresh
		}
		_ = json.NewEncoder(w).Encode(answer)
	}
}

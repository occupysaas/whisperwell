package server

import (
	"net/http"
	"testing"
)

// A tab that is still open from someone else doesn't act for whoever signed in last.
func TestRequestForSomeoneElse(t *testing.T) {
	t.Parallel()
	s, ada, _, _, _ := newPeopleSite(t)
	as := func(person string) *client {
		with := *ada
		with.header = ada.header.Clone()
		if with.header == nil {
			with.header = http.Header{}
		}
		with.header.Set("Whisperwell-Person", person)
		return &with
	}
	as(s.ada).zulip(200, "GET", "/users/me", "")
	for _, other := range []string{s.mei, "0", "x"} {
		as(other).zulip(401, "GET", "/users/me", "")
		as(other).want(401, "GET", "/whisperwell/1/tokens", "")
		as(other).want(401, "DELETE", "/whisperwell/1/session", "")
	}
	as(s.ada).want(204, "DELETE", "/whisperwell/1/session", "")
	as(s.mei).want(204, "DELETE", "/whisperwell/1/session", "") // nobody is signed in
}

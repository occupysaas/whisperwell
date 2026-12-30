// Adapted from Zulip: zerver/tests/test_auth_backends.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: use the test provider.

package server

import (
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
)

func TestPhone(t *testing.T) {
	s, _, _, _, id := newPeopleSite(t)
	p := newIssuer(t, s)
	c := s.anonymous()
	settings := c.want(200, "GET", "/api/v1/server_settings", "")
	start := settings.at("external_authentication_methods", 0, "login_url").(string)
	equal(t, "start", start, oidcPath+"/start/main")
	pad := strings.Repeat("aB012345", 8)
	for _, bad := range []string{
		"", pad[:63], pad + "0", strings.Repeat("g", 64),
		pad + "&mobile_flow_otp=" + pad, pad + "&return=/", pad + "&provider=main",
	} {
		lands(t, c, start+"?mobile_flow_otp="+bad, refused+"refused")
	}
	lands(t, c, start+"?desktop_flow_otp="+pad, refused+"desktop")
	begin := redirect(t, c, start+"?mobile_flow_otp="+pad)
	equal(t, "referrer", begin.Header.Get("Referrer-Policy"), "no-referrer")
	if strings.Contains(begin.Header.Get("Location"), pad) {
		t.Fatal("pad sent to provider")
	}
	provider, _ := url.Parse(begin.Header.Get("Location"))
	equal(t, "fresh sign-in", provider.Query().Get("prompt"), "login")
	path := p.answer(t, c, begin.Header.Get("Location"), "")
	finishOIDC(t, s.anonymous(), path, refused+"expired")
	end := redirect(t, c, path)
	equal(t, "referrer", end.Header.Get("Referrer-Policy"), "no-referrer")
	u, err := url.Parse(end.Header.Get("Location"))
	if err != nil || u.Scheme != "zulip" || u.Host != "login" || u.Path != "" {
		t.Fatal("wrong destination")
	}
	q := u.Query()
	equal(t, "fields", len(q), 4)
	equal(t, "site", q.Get("realm"), s.url)
	equal(t, "account", q.Get("user_id"), id)
	equal(t, "email", q.Get("email"), "noam@example.com")
	key, err := hex.DecodeString(q.Get("otp_encrypted_api_key"))
	if err != nil || len(key) != 32 {
		t.Fatal("wrong key form")
	}
	bytes, _ := hex.DecodeString(pad)
	for i := range key {
		key[i] ^= bytes[i]
	}
	c.want(401, "GET", "/whisperwell/1/me", "")
	cookie := begin.Cookies()[0]
	c.header.Set("Cookie", cookie.Name+"="+cookie.Value)
	finishOIDC(t, c, path, refused+"expired")
	equal(t, "issued once", s.count("SELECT count(*) FROM api_tokens"), 1)
	app := s.withToken(q.Get("email"), string(key))
	app.zulip(200, "GET", "/users/me", "")
	equal(t, "idle limit", s.count("SELECT count(*) FROM api_tokens t WHERE key_end(t) > now()+interval '89 days'"), 1)
	ada := s.signIn("ada@example.com")
	ada.want(204, "PUT", settingsPath, admins(`"Owners"`))
	s.exec("UPDATE api_tokens SET provider_signed_in_at=now()-interval '6 days'")
	fresh := app.zulip(200, "POST", "/users/me/api_key/regenerate", "").at("api_key").(string)
	equal(t, "original deadline", s.count("SELECT count(*) FROM api_tokens t WHERE key_end(t) < now()+interval '2 days'"), 1)
	req := httptest.NewRequest("GET", "/api/v1/events", nil)
	req.SetBasicAuth(q.Get("email"), fresh)
	service := auth.Service{DB: s.db}
	user, ok, err := service.KeyUser(httptest.NewRecorder(), req)
	if !ok || err != nil {
		t.Fatal("phone refused", err)
	}
	live := func() *auth.Now {
		batch := &pgx.Batch{}
		now := auth.Still(batch, user)
		if err := s.db.SendBatch(t.Context(), batch).Close(); err != nil {
			t.Fatal(err)
		}
		return now
	}
	var deadline time.Time
	if err := s.db.QueryRow(t.Context(), "SELECT provider_signed_in_at + interval '168 hours' FROM api_tokens").Scan(&deadline); err != nil {
		t.Fatal(err)
	}
	if now := live(); !now.OK || now.Until == nil || !now.Until.Equal(deadline) {
		t.Fatal("wrong live deadline")
	}
	ada.want(204, "PUT", settingsPath, admins(""))
	s.exec("UPDATE api_tokens SET provider_signed_in_at=now()-interval '8 days'")
	if live().OK {
		t.Fatal("live access after a week")
	}
	s.withToken(q.Get("email"), fresh).zulip(401, "GET", "/users/me", "")
}

func TestPhoneAnswers(t *testing.T) {
	s, _, _, _, _ := newPeopleSite(t)
	p, other := twoProviders(t, s)
	ada := s.signIn("ada@example.com")
	ada.want(204, "PUT", settingsPath, admins(`"Owners"`))
	c := s.anonymous()
	pad := strings.Repeat("01", 32)
	for _, start := range []string{"/start/partners?", "/start?provider=partners&"} {
		begin := redirect(t, c, oidcPath+start+"mobile_flow_otp="+pad)
		path := other.answer(t, c, begin.Header.Get("Location"), "")
		finishOIDC(t, c, path, noAccount)
	}
	begin := redirect(t, c, oidcPath+"/start?provider=main&mobile_flow_otp="+pad)
	path := p.answer(t, c, begin.Header.Get("Location"), `claims={"groups":["Owners"]}`)
	cookie := begin.Cookies()[0]
	c.http.Jar = nil // Both requests send the same cookie, even after one clears it.
	results := make(chan bool, 2)
	for range 2 {
		req, err := http.NewRequestWithContext(t.Context(), "GET", s.url+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(cookie)
		go func() {
			res, err := c.http.Do(req)
			if err != nil {
				t.Error("callback failed")
				results <- false
				return
			}
			_ = res.Body.Close()
			location := res.Header.Get("Location")
			if strings.HasPrefix(location, "zulip://login?") {
				results <- true
				return
			}
			if location != refused+"expired" {
				t.Error("unexpected failure")
			}
			results <- false
		}()
	}
	if <-results == <-results {
		t.Fatal("expected one successful callback")
	}
	equal(t, "one exchange", p.exchanges.Load(), int32(1))
	equal(t, "limited at sign-in", s.count("SELECT count(*) FROM api_tokens t WHERE key_end(t) = provider_signed_in_at + interval '168 hours'"), 1)
	equal(t, "groups applied", s.count("SELECT count(*) FROM users WHERE email='noam@example.com' AND administrator"), 1)
}

func TestPhoneDeactivated(t *testing.T) {
	s, _, _, _, id := newPeopleSite(t)
	p := newIssuer(t, s)
	c := s.anonymous()
	begin := redirect(t, c, oidcPath+"/start/main?mobile_flow_otp="+strings.Repeat("ab", 32))
	path := p.answer(t, c, begin.Header.Get("Location"), "")
	s.deactivate(id)
	finishOIDC(t, c, path, refused+"inactive")
	equal(t, "no key", s.count("SELECT count(*) FROM api_tokens"), 0)
}

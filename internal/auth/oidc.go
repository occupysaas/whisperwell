package auth

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"golang.org/x/oauth2"
)

const (
	oidcPath     = "/whisperwell/1/oidc"
	callbackPath = oidcPath + "/callback"
	settingsPath = "/whisperwell/1/sign-in-settings"
	attemptLife  = 10 * time.Minute
)

// OIDCRoutes registers sign-in and link operations without contacting the providers.
func (s *Service) OIDCRoutes(mux *http.ServeMux, origin string, configs []OIDCConfig) error {
	configs, err := checkOIDC(configs, origin)
	if err != nil {
		return err
	}
	o := &openID{accounts: s, origin: origin}
	s.openID = o
	for _, c := range configs {
		// An address for each provider shows which one an answer came from, even
		// if it doesn't say. The main one keeps the address registered there.
		redirect := origin + callbackPath
		if c.ID != mainProvider {
			redirect += "/" + c.ID
		}
		o.providers = append(o.providers, &provider{OIDCConfig: c, redirect: redirect})
	}
	mux.HandleFunc("GET "+oidcPath, httpapi.Handle(func(w http.ResponseWriter, r *http.Request) error {
		passwords, providers, err := s.SignInMethods(r.Context(), s.DB)
		if err != nil {
			return err
		}
		httpapi.JSON(w, 200, map[string]any{"passwords": passwords, "forgotten": passwords && s.Mail != nil, "providers": providers})
		return nil
	}))
	mux.HandleFunc("GET "+oidcPath+"/start", httpapi.Handle(o.start))
	mux.HandleFunc("GET "+oidcPath+"/start/{provider}", httpapi.Handle(o.start))
	mux.HandleFunc("POST "+oidcPath+"/logout", httpapi.Handle(o.logout))
	mux.HandleFunc("POST "+oidcPath+"/logout/{provider}", httpapi.Handle(o.logout))
	mux.HandleFunc("GET "+signedOutPath, httpapi.Handle(o.signedOut))
	mux.HandleFunc("GET "+oidcPath+"/link", s.Require(signedInOnly(o.linkInfo)))
	mux.HandleFunc("POST "+oidcPath+"/link", s.Require(signedInOnly(o.startLink)))
	mux.HandleFunc("DELETE "+oidcPath+"/link", s.Require(signedInOnly(o.unlink)))
	mux.HandleFunc("GET "+settingsPath, s.Require(signedInOnly(o.getSettings)))
	mux.HandleFunc("PUT "+settingsPath, s.Require(signedInOnly(o.changeSettings)))
	mux.HandleFunc("GET "+callbackPath, httpapi.Handle(func(w http.ResponseWriter, r *http.Request) error {
		return o.callback(w, r, mainProvider)
	}))
	mux.HandleFunc("GET "+callbackPath+"/{provider}", httpapi.Handle(func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("provider")
		if id == mainProvider {
			id = "-" // it has the address without an ID, and only that one
		}
		return o.callback(w, r, id)
	}))
	return nil
}

// SignInMethods says whether people may use passwords, and which providers there are.
func (s *Service) SignInMethods(ctx context.Context, db querier) (passwords bool, providers []api.SignInProvider, err error) {
	err = db.QueryRow(ctx, "SELECT passwords FROM sign_in_settings").Scan(&passwords)
	return passwords, s.openID.names(), err
}

// StartAddress is where signing in through a provider begins.
func StartAddress(provider string) string {
	return oidcPath + "/start/" + url.PathEscape(provider)
}

func (o *openID) names() []api.SignInProvider {
	all := []api.SignInProvider{}
	for _, p := range o.providers {
		all = append(all, api.SignInProvider{Id: p.ID, Name: p.Name})
	}
	return all
}

func oidcFailure(w http.ResponseWriter, r *http.Request, code, reason string) error {
	slog.Warn("OpenID sign-in failed", "reason", reason)
	http.Redirect(w, r, "/sign-in?error=oidc-"+code, http.StatusFound)
	return nil
}

func linkFailure(w http.ResponseWriter, r *http.Request, code, reason string) error {
	slog.Warn("OpenID link was not added", "reason", reason)
	http.Redirect(w, r, "/account?error=oidc-"+code, http.StatusFound)
	return nil
}

// attemptCookie goes to every callback address, because a browser has one attempt at a time.
func (p *provider) attemptCookie(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: "whisperwell_oidc", Value: value, Path: callbackPath, MaxAge: age,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(p.redirect, "https://"),
	})
}

func localReturn(path string) bool {
	// Leave room for state, nonce, verifier and base64 expansion in a 4 KiB cookie.
	if len(path) > 2500 || !strings.HasPrefix(path, "/") {
		return false
	}
	decoded, err := url.PathUnescape(path)
	return err == nil && !strings.HasPrefix(decoded, "//") && !strings.Contains(decoded, "\\") && strings.IndexFunc(decoded, unicode.IsControl) < 0
}

func (o *openID) start(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	q, err := url.ParseQuery(r.URL.RawQuery)
	id := r.PathValue("provider")
	if id == "" {
		id = q.Get("provider")
	} else if q.Has("provider") {
		return oidcFailure(w, r, "refused", "two providers")
	}
	if q.Has("desktop_flow_otp") {
		return oidcFailure(w, r, "desktop", "desktop flow")
	}
	p := o.provider(id)
	if p == nil {
		return oidcFailure(w, r, "unavailable", "disabled")
	}
	dest := q.Get("return")
	if !q.Has("return") {
		dest = "/"
	}
	if err != nil || len(q["provider"]) > 1 || len(q["return"]) > 1 || !localReturn(dest) {
		return oidcFailure(w, r, "refused", "invalid return path")
	}
	var options []oauth2.AuthCodeOption
	if q.Has("mobile_flow_otp") {
		pad := q.Get("mobile_flow_otp")
		if len(q["mobile_flow_otp"]) != 1 || !validPad(pad) || q.Has("return") {
			return oidcFailure(w, r, "refused", "invalid phone request")
		}
		// A link from someone else must not silently issue a key.
		options = append(options, oauth2.SetAuthURLParam("prompt", "login"))
		dest = "phone:" + pad
	}
	about, err := p.discover(oidc.ClientContext(r.Context(), providerHTTP))
	if err != nil {
		return oidcFailure(w, r, "unavailable", "discovery")
	}
	a := p.newAttempt(about, dest, options...)
	batch := &pgx.Batch{}
	batch.Queue("DELETE FROM oidc_attempts WHERE expires_at <= now()")
	batch.Queue("INSERT INTO oidc_attempts (cookie_hash, expires_at) VALUES ($1, $2)", p.attemptHash(a.cookie), time.Now().Add(attemptLife))
	if err := o.accounts.DB.SendBatch(r.Context(), batch).Close(); err != nil {
		return oidcFailure(w, r, "unavailable", "saving attempt")
	}
	p.attemptCookie(w, a.cookie, int(attemptLife.Seconds()))
	http.Redirect(w, r, a.url, http.StatusFound)
	return nil
}

// attempt is one trip to a provider: what the browser keeps, and where it goes.
type attempt struct{ cookie, url string }

// newAttempt makes up the secrets. dest is empty for adding a link, which always
// ends on the account page.
func (p *provider) newAttempt(about *endpoints, dest string, more ...oauth2.AuthCodeOption) attempt {
	state, nonce, verifier := newSecret(), newSecret(), oauth2.GenerateVerifier()
	return attempt{
		cookie: strings.Join([]string{state, nonce, verifier, base64.RawURLEncoding.EncodeToString([]byte(dest))}, "."),
		url:    about.client.AuthCodeURL(state, append(more, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))...),
	}
}

func (p *provider) attemptHash(value string) []byte {
	return hashSecret(p.Issuer + "\x00" + p.ClientID + "\x00" + p.redirect + "\x00" + value)
}

// takeAttempt ends the attempt in the cookie, whichever provider it was for, and
// returns whether it was for p. session is set if it was for adding a link, and invitation if
// it began on the page of one.
func (o *openID) takeAttempt(ctx context.Context, p *provider, cookie string) (mine bool, session, invitation []byte, started time.Time, err error) {
	hashes := [][]byte{}
	for _, each := range o.providers {
		hashes = append(hashes, each.attemptHash(cookie))
	}
	var hash []byte
	err = o.accounts.DB.QueryRow(ctx, `DELETE FROM oidc_attempts WHERE cookie_hash = ANY($1) AND expires_at > now()
		RETURNING cookie_hash, session_hash, invitation_hash, started_at`, hashes).Scan(&hash, &session, &invitation, &started)
	return bytes.Equal(hash, p.attemptHash(cookie)), session, invitation, started, err
}

// callback finishes an attempt at the address of the provider with this ID.
func (o *openID) callback(w http.ResponseWriter, r *http.Request, id string) error {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	p := o.provider(id)
	if p == nil {
		return oidcFailure(w, r, "unavailable", "disabled")
	}
	p.attemptCookie(w, "", -1)
	cookie, err := r.Cookie("whisperwell_oidc")
	if err != nil {
		return oidcFailure(w, r, "expired", "missing cookie")
	}
	parts := strings.Split(cookie.Value, ".")
	// This only chooses the page for a failure. The saved attempt says what is allowed.
	linking := len(parts) == 4 && parts[3] == ""
	fail := oidcFailure
	if linking {
		fail = linkFailure
	}
	ctx := oidc.ClientContext(r.Context(), providerHTTP)
	mine, session, invitation, started, err := o.takeAttempt(ctx, p, cookie.Value)
	if err == pgx.ErrNoRows || err == nil && len(parts) != 4 {
		return fail(w, r, "expired", "unknown or expired attempt")
	}
	if err != nil {
		return fail(w, r, "unavailable", "reading attempt")
	}
	if !mine {
		return fail(w, r, "refused", "answer from another provider")
	}
	state, nonce, verifier := parts[0], parts[1], parts[2]
	dest, err := base64.RawURLEncoding.DecodeString(parts[3])
	pad, phone := strings.CutPrefix(string(dest), "phone:")
	if err != nil || linking != (session != nil) || phone && !validPad(pad) || !phone && !linking && !localReturn(string(dest)) {
		return fail(w, r, "refused", "invalid return path")
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 {
		return fail(w, r, "refused", "state")
	}
	if q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != p.Issuer) {
		return fail(w, r, "refused", "response issuer")
	}
	if q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" {
		return fail(w, r, "refused", "authorization")
	}
	about, err := p.discover(ctx)
	if err != nil {
		return fail(w, r, "unavailable", "discovery")
	}
	if about.sendsIssuer && !q.Has("iss") {
		return fail(w, r, "refused", "missing response issuer")
	}
	tokens, err := about.client.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		return fail(w, r, "refused", "code exchange")
	}
	raw, _ := tokens.Extra("id_token").(string)
	person, err := about.verify(ctx, raw, p.Issuer, nonce, p.GroupsClaim)
	if err != nil {
		return fail(w, r, "refused", "ID token")
	}
	person.started = started
	if linking {
		return o.finishLink(w, r, session, person)
	}
	if person.groupsProblem == api.ProviderSettingsGroupsProblemMissing && about.userinfo != "" {
		matter, err := o.groupsMatter(ctx, p)
		if err != nil {
			return fail(w, r, "unavailable", "reading settings")
		}
		if matter {
			about.askGroups(ctx, person, tokens.AccessToken, p.GroupsClaim)
		}
	}
	identify := func(tx pgx.Tx) (int64, time.Duration, error) {
		// Another administrator may be signing in and losing the rights too.
		if err := person.checkLogout(ctx, tx); err != nil {
			return 0, 0, err
		}
		id, err := p.linkedAccount(ctx, tx, person, invitation)
		if err != nil {
			return 0, 0, err
		}
		life, err := o.followGroups(ctx, tx, id, p, person)
		return id, life, err
	}
	if phone {
		err = o.finishPhone(w, r, pad, person.providerLogin, identify)
		if err == nil {
			return nil
		}
	} else {
		err = o.accounts.startSession(w, r, person.providerLogin, identify)
	}
	switch err {
	case nil:
		http.Redirect(w, r, string(dest), http.StatusFound)
		return nil
	case errSignIn:
		return fail(w, r, "expired", "provider signed out")
	case errInactive, errNoAccount, errUnverified, errUseLink, errOtherAddress:
		return fail(w, r, err.Error(), err.Error())
	case errNotByAddress:
		// Whoever has the address at the provider needn't learn that it has an account.
		return fail(w, r, errNoAccount.Error(), err.Error())
	default:
		return fail(w, r, "unavailable", "saving session")
	}
}

var (
	errInactive   = errors.New("inactive")
	errNoAccount  = errors.New("no-account")
	errUnverified = errors.New("unverified")
	// The account has another way in, which has to be used to add this one.
	errNotByAddress = errors.New("the account has another way to sign in, or is an administrator's, so add the link on its account page")
)

// linkedAccount finds the account of someone who is signing in, by their link or,
// the first time, by their verified address. invitation is the secret of the one
// whose page they came from, or nil.
func (p *provider) linkedAccount(ctx context.Context, tx pgx.Tx, person *identity, invitation []byte) (int64, error) {
	var id int64
	var active bool
	// Lock users first, as when removing a link. The lock allows changing the
	// row, and lets others who hold a group refer to the account meanwhile.
	err := tx.QueryRow(ctx, `SELECT user_id, active FROM users JOIN oidc_links USING (user_id)
		WHERE issuer = $1 AND subject = $2 FOR NO KEY UPDATE`, person.issuer, person.subject).Scan(&id, &active)
	if err == nil && !active {
		return 0, errInactive
	}
	if err != pgx.ErrNoRows {
		return id, err
	}

	if !person.verified {
		return 0, errUnverified
	}
	if person.email == "" {
		return 0, errNoAccount
	}
	// A domain that is listed names the providers that are trusted with its addresses.
	listed, trusted, err := domainTrust(ctx, tx, person.email, p.ID)
	if err != nil {
		return 0, err
	}
	if listed && !trusted {
		return 0, errNoAccount
	}
	// users_email is unique on email. Both ends of the link are unique too.
	// Another provider than the main one must not open an account that someone
	// already uses, or a new administrator's.
	var guarded bool
	find := func() error {
		return tx.QueryRow(ctx, `SELECT user_id, active, password_hash <> '' OR administrator
			FROM users WHERE email_matches(email, $1) AND bot_type IS NULL FOR NO KEY UPDATE`, person.email).Scan(&id, &active, &guarded)
	}
	err = find()
	if err == pgx.ErrNoRows && (trusted || p.ID == mainProvider) {
		active = true
		id, err = invitedAccount(ctx, tx, person, invitation)
		if err == pgx.ErrNoRows && trusted {
			if id, err = newAccount(ctx, tx, person); err == pgx.ErrNoRows {
				err = find()
			}
		}
	}
	if err == pgx.ErrNoRows {
		return 0, errNoAccount
	}
	if err != nil {
		return 0, err
	}
	// The same person may have finished in another tab just before.
	var linked, same bool
	if err := tx.QueryRow(ctx, `SELECT count(*) > 0, coalesce(bool_or(issuer = $2 AND subject = $3), false)
		FROM oidc_links WHERE user_id = $1`, id, person.issuer, person.subject).Scan(&linked, &same); err != nil {
		return 0, err
	}
	if !same && guarded && p.ID != mainProvider {
		return 0, errNotByAddress
	}
	if !active {
		return 0, errInactive
	}
	if same {
		return id, nil
	}
	if linked {
		return 0, errNotByAddress
	}
	tag, err := tx.Exec(ctx, "INSERT INTO oidc_links (issuer, subject, user_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING", person.issuer, person.subject, id)
	if err == nil && tag.RowsAffected() == 0 {
		return 0, errNoAccount // someone else has just linked this identity
	}
	return id, err
}

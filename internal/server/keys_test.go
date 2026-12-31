package server

import (
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
)

func TestProgramKeys(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const email = "mei@example.com"
	const fetch = "/api/v1/fetch_api_key"
	const rotate = "/users/me/api_key/regenerate"
	app := s.anonymous()
	app.header.Set("Content-Type", "application/x-www-form-urlencoded")
	form := "client=Phone&username=" + email + "&password=" + url.QueryEscape(password)
	s.addBare("invited@example.com", "Invited", auth.Member)
	s.deactivate(s.ada)
	for _, name := range []string{email, "missing@example.com", "invited@example.com", "ada@example.com"} {
		equal(t, "wrong", app.want(401, "POST", fetch, "username="+name+"&password=wrong").at("code"), "AUTHENTICATION_FAILED")
	}
	got := app.want(200, "POST", fetch, form)
	equal(t, "person", got.at("user_id"), s.mei)
	equal(t, "address", got.at("email"), email)
	old := s.withToken(email, got.at("api_key").(string))
	mei := s.signIn(email)
	other := s.withToken(email, mei.zulip(200, "POST", "/fetch_api_key", form).at("api_key").(string))
	fresh := old.zulip(200, "POST", rotate, "").at("api_key").(string)
	if !regexp.MustCompile("^[A-Za-z0-9]{32}$").MatchString(fresh) {
		t.Fatal("wrong key form")
	}
	old.zulip(401, "POST", rotate, "")
	other.zulip(200, "GET", "/users/me", "")
	key := s.withToken(email, fresh)
	key.zulip(200, "GET", "/users/me", "")
	list := mei.want(200, "GET", "/whisperwell/1/tokens", "")
	equal(t, "program", list.at(0, "program"), true)
	equal(t, "name", list.at(0, "name"), "Phone")
	s.exec("UPDATE api_tokens SET last_used_at=now()-interval '91 days'")
	key.zulip(401, "POST", rotate, "")
	equal(t, "expired", len(mei.want(200, "GET", "/whisperwell/1/tokens", "").body.([]any)), 0)
	s.exec("UPDATE sign_in_settings SET passwords=false")
	equal(t, "off", app.want(401, "POST", fetch, form).at("code"), "PASSWORD_AUTH_DISABLED")
}

func TestEndOtherAccess(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const tokens = "/whisperwell/1/tokens"
	mei := s.signIn("mei@example.com")
	other := s.signIn("mei@example.com")
	ada := s.signIn("ada@example.com")
	mei.want(400, "POST", tokens, `{"name":"demo"}`)
	mei.want(400, "POST", tokens, `{"name":"demo","current":"wrong"}`)
	script := mei.key("mei@example.com")
	script.want(403, "DELETE", tokens, "")
	rotated := script.zulip(200, "POST", "/users/me/api_key/regenerate", "").at("api_key").(string)
	if !strings.HasPrefix(rotated, "whisperwell_") {
		t.Fatal("manual key lost its prefix")
	}
	script.zulip(401, "GET", "/users/me", "")
	script = s.withToken("mei@example.com", rotated)
	script.zulip(200, "GET", "/users/me", "")
	mei.want(204, "DELETE", tokens, "")
	script.want(401, "GET", "/whisperwell/1/me", "")
	other.want(401, "GET", tokens, "")
	mei.want(200, "GET", tokens, "")
	ada.want(200, "GET", tokens, "")
}

func TestKeyProof(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const tokens = "/whisperwell/1/tokens"
	const body = `{"name":"demo"}`
	mei := s.signIn("mei@example.com")
	s.exec("UPDATE sessions SET issuer = 'example', signed_in_at = NULL")
	mei.want(400, "POST", tokens, body)
	s.exec("UPDATE sessions SET signed_in_at = now() - interval '11 minutes'")
	mei.want(400, "POST", tokens, body)
	s.exec("UPDATE sessions SET signed_in_at = now()")
	s.exec("UPDATE sign_in_settings SET passwords = false")
	mei.want(201, "POST", tokens, body)
	s.exec("UPDATE sessions SET signed_in_at = now() - interval '11 minutes'")
	mei.want(400, "POST", tokens, `{"name":"demo","current":"`+password+`"}`)
}

func TestKeyLimits(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const email = "mei@example.com"
	mei := s.signIn(email)
	script := mei.key(email)
	s.exec(`INSERT INTO api_tokens (user_id, name, token_hash, program, created_at)
        SELECT $1, i::text, sha256(i::text::bytea), true, now() - i * interval '1 day' FROM generate_series(1, 50) i`, s.mei)
	s.exec("UPDATE api_tokens SET last_used_at = now() WHERE name = '50'")
	app := s.anonymous()
	app.header.Set("Content-Type", "application/x-www-form-urlencoded")
	const fetch = "/api/v1/fetch_api_key"
	app.want(200, "POST", fetch, "username="+email+"&password="+url.QueryEscape(password))
	equal(t, "limit", s.count("SELECT count(*) FROM api_tokens WHERE program"), 50)
	equal(t, "oldest use", s.count("SELECT count(*) FROM api_tokens WHERE name = '49'"), 0)
	script.zulip(200, "GET", "/users/me", "")
	for range 10 {
		app.want(401, "POST", fetch, "username="+email+"&password=wrong")
		mei.want(400, "POST", "/whisperwell/1/tokens", `{"name":"demo","current":"wrong"}`)
	}
	equal(t, "limited", app.want(429, "POST", fetch, "username="+email+"&password=wrong").at("code"), "RATE_LIMIT_HIT")
	app.want(429, "POST", "/whisperwell/1/session", `{"email":"mei@example.com","password":"wrong"}`)
	mei.want(429, "POST", "/whisperwell/1/tokens", `{"name":"demo","current":"wrong"}`)
}

func TestEndedKeysTakeNoPlace(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const email = "mei@example.com"
	app := s.anonymous()
	app.header.Set("Content-Type", "application/x-www-form-urlencoded")
	fetch := func() string {
		return app.want(200, "POST", "/api/v1/fetch_api_key", "username="+email+"&password="+url.QueryEscape(password)).at("api_key").(string)
	}
	script := s.withToken(email, fetch())
	s.exec("UPDATE api_tokens SET created_at = now() - interval '40 days', last_used_at = now() - interval '30 days' WHERE program")
	s.exec(`INSERT INTO api_tokens (user_id, name, token_hash, program, created_at, last_used_at, provider_signed_in_at, group_limited)
        SELECT $1, 'phone', sha256(i::text::bytea), true, now() - interval '8 days', now() - interval '1 day', now() - interval '8 days', true FROM generate_series(1, 49) i`, s.mei)
	fetch()
	script.zulip(200, "GET", "/users/me", "")
	equal(t, "ended", s.count("SELECT count(*) FROM api_tokens WHERE name = 'phone'"), 0)
}

// Hold the account until every request has checked its password or key.
func TestKeysInFlight(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"active = false", "password_hash = ''", "expire", "replace"} {
		t.Run(change, func(t *testing.T) {
			s := newSite(t)
			const email = "mei@example.com"
			app := s.anonymous()
			app.header.Set("Content-Type", "application/x-www-form-urlencoded")
			path := "/api/v1/fetch_api_key"
			form := "username=" + email + "&password=" + url.QueryEscape(password)
			n := 1
			if change == "expire" || change == "replace" {
				key := app.want(200, "POST", path, form).at("api_key").(string)
				app = s.withToken(email, key)
				path, form = "/api/v1/users/me/api_key/regenerate", ""
				if change == "replace" {
					n = 2
				}
			}
			tx, err := s.db.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(t.Context()) }()
			if _, err = tx.Exec(t.Context(), "SELECT FROM users WHERE user_id = $1 FOR NO KEY UPDATE", s.mei); err != nil {
				t.Fatal(err)
			}
			results := make(chan int, n)
			for range n {
				go func() {
					status, err := app.send("POST", path, form)
					if err != nil {
						t.Error(err)
					}
					results <- status
				}()
			}
			s.waiting(n)
			switch change {
			case "expire":
				_, err = tx.Exec(t.Context(), "UPDATE api_tokens SET last_used_at = now() - interval '91 days'")
			case "replace":
			default:
				_, err = tx.Exec(t.Context(), "UPDATE users SET "+change+" WHERE user_id = $1", s.mei)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			statuses := map[int]int{}
			for range n {
				statuses[<-results]++
			}
			equal(t, "refused", statuses[401], 1)
			equal(t, "made", statuses[200], n-1)
			equal(t, "live", s.count("SELECT count(*) FROM api_tokens t WHERE key_end(t) > now()"), n-1)
		})
	}
}

// The live queue gets the same end as a new request. Reading it doesn't
// extend the key, even when the saved use is old.
func TestKeyDeadline(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const email = "mei@example.com"
	mei := s.signIn(email)
	key := mei.zulip(200, "POST", "/fetch_api_key", "password="+url.QueryEscape(password)).at("api_key").(string)
	req := httptest.NewRequest("GET", "/api/v1/events", nil)
	req.SetBasicAuth(email, key)
	service := auth.Service{DB: s.db}
	u, ok, err := service.KeyUser(httptest.NewRecorder(), req)
	if err != nil || !ok {
		t.Fatal("key refused", err)
	}
	check := func() *auth.Now {
		batch := &pgx.Batch{}
		now := auth.Still(batch, u)
		if err := s.db.SendBatch(t.Context(), batch).Close(); err != nil {
			t.Fatal(err)
		}
		return now
	}
	s.exec("UPDATE api_tokens SET last_used_at = now() - interval '89 days'")
	var end time.Time
	if err := s.db.QueryRow(t.Context(), "SELECT last_used_at + interval '2160 hours 1 minute' FROM api_tokens").Scan(&end); err != nil {
		t.Fatal(err)
	}
	now := check()
	if !now.OK || now.Until == nil || !now.Until.Equal(end) {
		t.Fatal("wrong queue deadline")
	}
	s.withToken(email, key).zulip(200, "GET", "/users/me", "")
	if next := check(); !next.OK || next.Until == nil || !next.Until.After(end) {
		t.Fatal("a new use did not extend the key")
	}
	s.exec("UPDATE api_tokens SET last_used_at = now() - interval '91 days'")
	if check().OK {
		t.Fatal("queue still has access")
	}
}

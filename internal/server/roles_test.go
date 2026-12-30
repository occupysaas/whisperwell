package server

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
)

// An administrator could get into an account before it was an owner's. Neither
// that nor anything else may give them an owner's rights.
func TestOnlyOwnersTouchOwners(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	key := noam.key("noam@example.com")
	ada.zulip(200, "PATCH", "/users/"+s.mei, "role=200")
	link := mei.want(200, "POST", peoplePath+"/"+noamID+"/link", "").at("token").(string)
	ada.zulip(200, "PATCH", "/users/"+noamID, "role=100")
	noam.want(401, "GET", "/whisperwell/1/me", "")
	key.want(401, "GET", "/whisperwell/1/me", "")
	s.anonymous().want(401, "POST", sessionPath, fmt.Sprintf(`{"email":"noam@example.com","password":%q}`, password))
	s.anonymous().want(400, "POST", passwordPath, fmt.Sprintf(`{"token":%q,"password":%q}`, link, password))

	s.exec("INSERT INTO oidc_links VALUES ('https://id.example.com', 'noam', $1)", noamID)
	if err := auth.Allow(t.Context(), s.db, auth.ChangeEmails, "mei@example.com", true); err != nil {
		t.Fatal(err)
	}
	mei = s.signIn("mei@example.com")
	mei.want(403, "POST", peoplePath+"/"+noamID+"/link", "")
	mei.want(403, "DELETE", peoplePath+"/"+noamID+"/oidc-link", "")
	mei.want(403, "POST", peoplePath, `{"name":"Kim","email":"kim@example.com","role":100}`)
	mei.zulip(400, "PATCH", "/users/"+noamID, "new_email=mine@example.com")
	mei.zulip(400, "PATCH", "/users/"+noamID, "role=400")
	mei.zulip(400, "PATCH", "/users/"+s.mei, "role=100")
	mei.zulip(400, "DELETE", "/users/"+noamID, "")

	ada.want(200, "POST", peoplePath, `{"name":"Kim","email":"kim@example.com","role":100}`)
	ada.want(400, "POST", peoplePath, `{"name":"Lee","email":"lee@example.com","role":150}`)
	token := ada.want(200, "POST", peoplePath+"/"+noamID+"/link", "").at("token").(string)
	s.anonymous().want(204, "POST", passwordPath, fmt.Sprintf(`{"token":%q,"password":%q}`, token, password))
	s.signIn("noam@example.com").zulip(200, "DELETE", "/users/"+s.ada, "")
	noam = s.signIn("noam@example.com")
	s.exec("UPDATE users SET role = 200 WHERE user_id = $1", s.mei)
	mei.zulip(400, "POST", "/users/"+s.ada+"/reactivate", "")
	noam.zulip(200, "POST", "/users/"+s.ada+"/reactivate", "")
}

// A request that began before its person became an owner must not finish as one.
func TestRequestsWhileBecomingAnOwner(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ method, path, kind, body string }{
		{"PATCH", "/json/users/", "application/x-www-form-urlencoded", "role=100"},
		{"POST", "/whisperwell/1/tokens", "application/json", `{"name":"mine"}`},
	} {
		s, ada, mei, noam, noamID := newPeopleSite(t)
		if tt.method == "PATCH" {
			tt.path += s.mei
		}
		// The client sends the body when the server asks for it, and the server
		// does that once it knows who is asking.
		body := &lateBody{Reader: strings.NewReader(tt.body), before: func() {
			if status, err := ada.send("PATCH", "/json/users/"+noamID, "role=100"); status != 200 {
				t.Errorf("becoming an owner = %d %v", status, err)
			}
		}}
		req, err := http.NewRequestWithContext(t.Context(), tt.method, s.url+tt.path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header = noam.header.Clone()
		req.Header.Set("Content-Type", tt.kind)
		req.Header.Set("Expect", "100-continue")
		answer, err := (&http.Client{Jar: noam.http.Jar, Transport: &http.Transport{ExpectContinueTimeout: time.Minute, DisableKeepAlives: true}}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = answer.Body.Close()
		equal(t, tt.path, answer.StatusCode, 401)
		equal(t, "keys", s.count("SELECT count(*) FROM api_tokens"), 0)
		mei.want(403, "GET", peoplePath, "")
	}
}

type lateBody struct {
	io.Reader
	before func()
}

func (b *lateBody) Read(p []byte) (int, error) {
	if b.before != nil {
		b.before()
		b.before = nil
	}
	return b.Reader.Read(p)
}

// Someone's real address can look like one that stands in for a hidden one.
func TestAddressLikeAStandIn(t *testing.T) {
	t.Parallel()
	s, ada, _, _, noamID := newPeopleSite(t)
	s.exec("UPDATE users SET email = 'user" + s.mei + "@whisperwell.invalid' WHERE user_id = " + noamID)
	for address, want := range map[string]string{"user" + noamID: noamID, "user" + s.ada: s.ada} {
		equal(t, address, ada.zulip(200, "GET", "/users/"+address+"@whisperwell.invalid", "").at("user", "user_id"), want)
	}
	// It could be either of them.
	ada.zulip(400, "GET", "/users/user"+s.mei+"@whisperwell.invalid", "")
	ada.zulip(400, "GET", "/users/User"+s.mei+"@WHISPERWELL.invalid", "")
	s.exec("UPDATE users SET email = 'user999@whisperwell.invalid' WHERE user_id = " + noamID)
	equal(t, "real", ada.zulip(200, "GET", "/users/user999@whisperwell.invalid", "").at("user", "user_id"), noamID)
}

func TestLastOwner(t *testing.T) {
	t.Parallel()
	s, ada, _, _, noamID := newPeopleSite(t)
	ada.zulip(400, "PATCH", "/users/"+s.ada, "role=400")
	ada.zulip(200, "PATCH", "/users/"+noamID, "role=100")
	// Noam is an owner now, but has no way to sign in yet.
	ada.zulip(400, "PATCH", "/users/"+s.ada, "role=400")
	ada.zulip(400, "DELETE", "/users/"+s.ada, "")
	ada.zulip(400, "DELETE", "/users/me", "")
	equal(t, "still the owner", s.one("SELECT role::text || active FROM users WHERE user_id = $1", s.ada), "100true")

	// Two owners who step down at once can't both do it.
	token := ada.want(200, "POST", peoplePath+"/"+noamID+"/link", "").at("token").(string)
	s.anonymous().want(204, "POST", passwordPath, fmt.Sprintf(`{"token":%q,"password":%q}`, token, password))
	noam := s.signIn("noam@example.com")
	results := make(chan int, 2)
	for c, id := range map[*client]string{ada: s.ada, noam: noamID} {
		go func() {
			status, err := c.send("PATCH", "/json/users/"+id, "role=200")
			if err != nil {
				t.Error(err)
			}
			results <- status
		}()
	}
	if a, b := <-results, <-results; a+b != 600 {
		t.Errorf("got %d and %d, want one success and one refusal", a, b)
	}
	equal(t, "owners", s.count("SELECT count(*) FROM users WHERE role = 100"), 1)
}

// An owner's way in can also end with a provider or with passwords.
func TestLastOwnerWithProviders(t *testing.T) {
	s := newSite(t)
	noam := s.addUser("noam@example.com", "Noam Levy", auth.Owner)
	main, partners := twoProviders(t, s)
	s.exec("UPDATE users SET password_hash = '' WHERE user_id = $1", s.ada)
	s.exec("INSERT INTO oidc_links VALUES ($1, 'ada', $2)", partners.url, s.ada)
	owner := s.signIn("noam@example.com")
	// Ada can only come through partners, which isn't set up for a moment.
	s.serve(main)
	owner.zulip(400, "PATCH", "/users/"+noam, "role=400")
	owner.want(204, "DELETE", peoplePath+"/"+s.ada+"/oidc-link", "")
	s.exec("INSERT INTO oidc_links VALUES ($1, 'ada', $2)", partners.url, s.ada)
	s.serve(main, partners)
	// Without Ada's link nobody but Noam could sign in, and Noam can.
	owner.zulip(200, "PATCH", "/users/"+s.mei, "role=200")
	owner.zulip(200, "PATCH", "/users/"+noam, "role=200")
	equal(t, "Ada is the owner", s.count("SELECT count(*) FROM users WHERE role = 100"), 1)

	// Mei comes through a provider and wants to end passwords, but the only owner needs one.
	mei := main.signIn(t, s, `{"sub":"mei","email":"mei@example.com"}`, oidcDest)
	s.exec("DELETE FROM oidc_links WHERE user_id = $1", s.ada)
	s.exec("UPDATE users SET password_hash = 'something' WHERE user_id = $1", s.ada)
	mei.want(400, "PUT", settingsPath, `{"passwords":false,"accountDomains":[]}`)
	s.exec("INSERT INTO oidc_links VALUES ($1, 'ada', $2)", partners.url, s.ada)
	mei.want(204, "PUT", settingsPath, `{"passwords":false,"accountDomains":[]}`)
}

// A database from before there were roles gets one owner.
func TestFirstOwner(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	first := s.addUser("noam@example.com", "Noam Levy", auth.Administrator)
	second := s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
	owner := func(about, want string) {
		t.Helper()
		if _, err := New(Config{App: fstest.MapFS{}, DB: s.db}); err != nil {
			t.Fatal(err)
		}
		equal(t, about, s.one("SELECT coalesce(string_agg(user_id::text, ' ' ORDER BY user_id), '') FROM users WHERE role = 100"), want)
	}
	s.exec("UPDATE users SET role = 200 WHERE user_id = $1", s.ada)
	s.exec("UPDATE users SET active = false WHERE user_id = $1", s.ada)
	s.exec("UPDATE users SET password_hash = '' WHERE user_id IN ($1, $2)", first, second)
	owner("nobody can sign in", "")
	s.exec("UPDATE users SET password_hash = 'something', reset_hash = 'x', reset_until = now() + interval '1 day' WHERE user_id = $1", second)
	s.exec("INSERT INTO password_requests (hash, user_id) VALUES ('y', $1)", second)
	s.exec("INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('a', $1, now() + interval '1 day')", second)
	s.exec("INSERT INTO api_tokens (user_id, name, token_hash) VALUES ($1, 'old', 'b')", second)
	owner("the oldest who can", second)
	equal(t, "sessions and keys", s.count("SELECT count(*) FROM sessions")+s.count("SELECT count(*) FROM api_tokens"), 0)
	equal(t, "links", s.count("SELECT count(*) FROM users WHERE reset_hash IS NOT NULL")+s.count("SELECT count(*) FROM password_requests"), 0)
	equal(t, "password", s.one("SELECT password_hash FROM users WHERE user_id = $1", second), "something")
	s.exec("UPDATE users SET active = true, password_hash = 'something' WHERE user_id IN ($1, $2)", s.ada, first)
	owner("only once", second)
}

func TestPermissionsFromTheServer(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	allow := func(ok bool, p auth.Permission, email string, give bool) {
		t.Helper()
		if err := auth.Allow(t.Context(), s.db, p, email, give); (err == nil) != ok {
			t.Errorf("%s for %s: %v", p, email, err)
		}
	}
	kim := url.Values{"email": {"kim@example.com"}, "password": {password}, "full_name": {"Kim"}}.Encode()
	allow(false, auth.CreateUsers, "mei@example.com", true) // a member
	allow(false, auth.CreateUsers, "nobody@example.com", true)
	allow(false, "everything", "ada@example.com", true)
	ada.zulip(200, "PATCH", "/users/"+s.mei, "role=200")
	mei.zulip(400, "POST", "/users", kim)
	allow(true, auth.CreateUsers, "MEI@example.com", true)
	mei.want(401, "GET", "/whisperwell/1/me", "") // someone else could have had this session
	mei = s.signIn("mei@example.com")
	allow(true, auth.CreateUsers, "mei@example.com", true)
	mei.want(200, "GET", "/whisperwell/1/me", "")
	mei.zulip(400, "PATCH", "/users/"+noamID, "new_email=other@example.com") // that is the other one
	ada.zulip(200, "PATCH", "/users/"+s.mei, "role=300")
	mei.zulip(400, "POST", "/users", kim)
	ada.zulip(200, "PATCH", "/users/"+s.mei, "role=200")
	id := number(mei.zulip(200, "POST", "/users", kim).at("user_id"))
	equal(t, "role", s.one("SELECT role::text FROM users WHERE user_id = $1", id), "400")
	s.signIn("kim@example.com")

	// Another administrator can't get the permission by getting into the account.
	ada.zulip(200, "PATCH", "/users/"+noamID, "role=200")
	noam := s.signIn("noam@example.com")
	noam.want(409, "POST", peoplePath+"/"+s.mei+"/link", "")
	ada.want(409, "POST", peoplePath+"/"+s.mei+"/link", "")
	allow(true, auth.ChangeEmails, "noam@example.com", true)
	noam = s.signIn("noam@example.com")
	noam.zulip(400, "PATCH", "/users/"+s.mei, "new_email=mine@example.com")
	allow(true, auth.CreateUsers, "noam@example.com", true)
	noam = s.signIn("noam@example.com")
	noam.want(200, "POST", peoplePath+"/"+s.mei+"/link", "")
	allow(true, auth.CreateUsers, "noam@example.com", false)

	// Deactivating ends it.
	ada.zulip(200, "DELETE", "/users/"+s.mei, "")
	ada.zulip(200, "POST", "/users/"+s.mei+"/reactivate", "")
	equal(t, "ended", s.count("SELECT count(*) FROM users WHERE can_create_users"), 0)
	allow(true, auth.CreateUsers, "mei@example.com", true)
	allow(true, auth.CreateUsers, "mei@example.com", false)
	s.signIn("mei@example.com").zulip(400, "POST", "/users", strings.Replace(kim, "kim", "lee", 1))
}

func TestNewAddress(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	smtp, _ := withMail(s)
	noamID := s.addUser("noam@example.com", "Noam Levy", auth.Member)
	if err := auth.Allow(t.Context(), s.db, auth.ChangeEmails, "ada@example.com", true); err != nil {
		t.Fatal(err)
	}
	ada, noam := s.signIn("ada@example.com"), s.signIn("noam@example.com")
	link := ada.want(200, "POST", peoplePath+"/"+noamID+"/link", "").at("token").(string)
	s.exec("INSERT INTO oidc_links VALUES ('https://id.example.com', 'noam', $1)", noamID)
	// A change that is refused changes nothing.
	ada.zulip(400, "PATCH", "/users/"+noamID, "role=300&new_email=ada@example.com")
	equal(t, "role", s.one("SELECT role::text FROM users WHERE user_id = $1", noamID), "400")
	noam.want(200, "GET", "/whisperwell/1/me", "")

	ada.zulip(200, "PATCH", "/users/"+noamID, "new_email=new@example.com")
	noam.want(401, "GET", "/whisperwell/1/me", "")
	s.anonymous().want(400, "POST", passwordPath, fmt.Sprintf(`{"token":%q,"password":%q}`, link, password))
	s.signIn("new@example.com")
	equal(t, "links", s.count("SELECT count(*) FROM oidc_links"), 1)

	comment := url.Values{"deactivation_notification_comment": {"Thank you\nfor everything"}}.Encode()
	ada.zulip(400, "DELETE", "/users/"+noamID, "deactivation_notification_comment="+strings.Repeat("x", 2001))
	for _, action := range []string{"delete_profile", "delete_public_channel_messages", "delete_private_channel_messages", "delete_direct_messages"} {
		ada.zulip(400, "DELETE", "/users/"+noamID+"?actions="+url.QueryEscape(`{"`+action+`":true}`), "")
	}
	equal(t, "still active", s.count("SELECT count(*) FROM users WHERE active"), 3)
	ada.zulip(200, "DELETE", "/users/"+noamID+"?actions="+url.QueryEscape(`{"delete_profile":false}`), comment)
	for until := time.Now().Add(10 * time.Second); len(smtp.Messages()) < 2 && time.Now().Before(until); {
		time.Sleep(10 * time.Millisecond)
	}
	got := fmt.Sprint(smtp.Messages())
	for _, part := range []string{"noam@example.com", "new@example.com", "Thank you for everything"} {
		if !strings.Contains(got, part) {
			t.Errorf("no %q in %s", part, got)
		}
	}
}

// Bots come with B1. What happens to them when a person changes is settled here.
func TestBotsOfAPerson(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	bot := s.one(`INSERT INTO users (email, display_name, password_hash, bot_type, bot_owner_id)
		VALUES ('helper-bot@example.com', 'Helper', '', 1, $1) RETURNING user_id::text`, s.mei)
	s.exec("INSERT INTO api_tokens (user_id, name, token_hash) VALUES ($1, 'bot', 'z')", bot)
	seen := ada.zulip(200, "GET", "/users/"+bot, "")
	equal(t, "bot", seen.at("user", "is_bot"), true)
	equal(t, "kind", seen.at("user", "bot_type"), 1.0)
	equal(t, "owner", number(seen.at("user", "bot_owner_id")), s.mei)
	equal(t, "only people", ada.want(200, "GET", peoplePath, "").at("total"), 3.0)

	mei.zulip(200, "PATCH", "/users/"+bot, "full_name=Helper+2")
	// GHSA-c3cp-ggg5-9xw5: owning a bot doesn't allow changing its role.
	mei.zulip(400, "PATCH", "/users/"+bot, "role=200")
	ada.zulip(400, "DELETE", "/users/"+bot, "")
	ada.zulip(200, "DELETE", "/users/"+s.mei, "")
	equal(t, "deactivated with Mei", s.count("SELECT count(*) FROM users WHERE NOT active"), 2)
	equal(t, "keys", s.count("SELECT count(*) FROM api_tokens"), 0)
	ada.zulip(200, "POST", "/users/"+bot+"/reactivate", "")
	equal(t, "new owner", s.one("SELECT bot_owner_id::text FROM users WHERE user_id = $1", bot), s.ada)
	_ = noamID
}

func TestWhoSeesAddresses(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	gus := s.addUser("gus@example.com", "Gus Okafor", auth.Guest)
	guest := s.signIn("gus@example.com")
	s.exec("UPDATE users SET role = 300 WHERE user_id = $1", noamID)
	for visibility, want := range map[int]string{1: "owner moderator member guest", 2: "owner moderator member", 3: "owner", 4: "", 5: "owner moderator"} {
		s.exec("UPDATE users SET email_visibility = $1 WHERE user_id = $2", visibility, gus)
		s.exec("UPDATE users SET email_visibility = $1 WHERE user_id = $2", visibility, s.mei)
		got := []string{}
		for _, viewer := range []struct {
			name string
			c    *client
			whom string
		}{{"owner", ada, "mei"}, {"moderator", noam, "mei"}, {"member", mei, "gus"}, {"guest", guest, "mei"}} {
			id := map[string]string{"mei": s.mei, "gus": gus}[viewer.whom]
			sees := viewer.c.zulip(200, "GET", "/users/"+id, "").at("user", "delivery_email") != nil
			status := 400
			if sees {
				got, status = append(got, viewer.name), 200
			}
			viewer.c.zulip(status, "GET", "/users/"+viewer.whom+"@example.com", "")
		}
		equal(t, fmt.Sprint("visibility ", visibility), strings.Join(got, " "), want)
	}
	equal(t, "own address", guest.zulip(200, "GET", "/users/me", "").at("delivery_email"), "gus@example.com")
	s.anonymous().zulip(401, "GET", "/users", "")
}

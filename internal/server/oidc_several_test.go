package server

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
)

// twoProviders gives the site a main provider and another one, partners.
func twoProviders(t *testing.T, s *site) (main, partners *fakeIssuer) {
	main, partners = fakeProvider(t, ""), fakeProvider(t, "partners")
	s.serve(main, partners)
	return main, partners
}

func (p *fakeIssuer) signIn(t *testing.T, s *site, claims, want string) *client {
	t.Helper()
	c := s.anonymous()
	path, _ := p.start(t, c, "claims="+claims)
	finishOIDC(t, c, path, want)
	return c
}

// link asks for a link to p and returns where p sends the person back to.
func (p *fakeIssuer) link(t *testing.T, c *client, scenario string) string {
	t.Helper()
	body := fmt.Sprintf(`{"provider":%q,"current":%q}`, p.id, password)
	address := c.want(200, "POST", ownLink, body).at("url").(string)
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "asks again", u.Query().Get("prompt"), "login")
	return p.answer(t, c, address, scenario)
}

// lands follows a callback that belongs to someone who is signed in already.
func lands(t *testing.T, c *client, path, want string) {
	t.Helper()
	equal(t, "destination", redirect(t, c, path).Header.Get("Location"), want)
}

// without leaves iss out of a callback.
func without(path string) string {
	u, _ := url.Parse(path)
	q := u.Query()
	q.Del("iss")
	return u.Path + "?" + q.Encode()
}

func (s *site) links(id string) string {
	s.t.Helper()
	var all string
	if err := s.db.QueryRow(s.t.Context(), "SELECT coalesce(string_agg(subject, ' ' ORDER BY subject), '') FROM oidc_links WHERE user_id = $1", id).Scan(&all); err != nil {
		s.t.Fatal(err)
	}
	return all
}

const (
	noAccount  = refused + "no-account"
	linkFailed = "/account?error=oidc-"
	asMei      = `{"sub":"mei","email":"mei@example.com"}`
)

func TestSeveralProviders(t *testing.T) {
	s := newSite(t)
	main, partners := twoProviders(t, s)
	info := s.anonymous().want(200, "GET", oidcPath, "")
	equal(t, "order", fmt.Sprint(info.at("providers")), "[map[id:main name:single sign-on] map[id:partners name:partners]]")
	equal(t, "nothing else", len(info.body.(map[string]any)), 3)

	// One that is down stops neither the page nor the other.
	partners.down.Store(true)
	s.anonymous().want(200, "GET", oidcPath, "")
	lands(t, s.anonymous(), oidcPath+"/start?provider=partners", refused+"unavailable")
	c := main.signIn(t, s, asMei, oidcDest)
	equal(t, "account", c.want(200, "GET", "/whisperwell/1/me", "").at("userId"), s.mei)
	partners.down.Store(false)

	lands(t, s.anonymous(), oidcPath+"/start?provider=other", refused+"unavailable")
	lands(t, s.anonymous(), oidcPath+"/start?provider=partners&provider=main", refused+"refused")
	lands(t, s.anonymous(), callback+"/other", refused+"unavailable")
	lands(t, s.anonymous(), callback+"/main", refused+"unavailable")
}

func TestSlowProvider(t *testing.T) {
	s := newSite(t)
	main, slow := fakeProvider(t, ""), fakeProvider(t, "slow")
	hold := make(chan struct{})
	slow.hold = hold
	s.serve(main, slow)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.anonymous().send("GET", oidcPath+"/start?provider=slow", "")
	}()
	for slow.discoveries.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	// It is still waiting for its provider.
	s.anonymous().want(200, "GET", oidcPath, "")
	main.signIn(t, s, asMei, oidcDest)
	close(hold)
	<-done
}

func TestProviderMixUp(t *testing.T) {
	s := newSite(t)
	main, partners := twoProviders(t, s)
	for _, tc := range []struct{ from, to *fakeIssuer }{{main, partners}, {partners, main}} {
		c := s.anonymous()
		path, cookie := tc.from.start(t, c, "claims="+asMei)
		// The other provider's address, with its own name on the answer or none.
		q, _ := url.ParseQuery(strings.SplitN(path, "?", 2)[1])
		q.Set("iss", tc.to.url)
		finishOIDC(t, c, tc.to.callback()+"?"+q.Encode(), refused+"refused")
		// The attempt is used up, also at the right address.
		c.header.Set("Cookie", cookie.Name+"="+cookie.Value)
		finishOIDC(t, c, path, refused+"expired")

		c = s.anonymous()
		path, _ = tc.from.start(t, c, "claims="+asMei)
		finishOIDC(t, c, without(tc.to.callback()+"?"+strings.SplitN(path, "?", 2)[1]), refused+"refused")

		// The right address, but the answer says it is from the other.
		c = s.anonymous()
		path, _ = tc.from.start(t, c, "claims="+asMei)
		finishOIDC(t, c, strings.Replace(path, "iss="+url.QueryEscape(tc.from.url), "iss="+url.QueryEscape(tc.to.url), 1), refused+"refused")
	}
	equal(t, "no code was sent", main.exchanges.Load()+partners.exchanges.Load(), int32(0))
	equal(t, "nobody was linked", s.links(s.mei), "")
}

func TestAnnouncedIssuer(t *testing.T) {
	s := newSite(t)
	main, partners := fakeProvider(t, ""), fakeProvider(t, "partners")
	partners.announces.Store(true)
	s.serve(main, partners)
	c := s.anonymous()
	path, _ := partners.start(t, c, "normal")
	finishOIDC(t, c, without(path), refused+"refused")
	equal(t, "no code was sent", partners.exchanges.Load(), int32(0))
	c = s.anonymous()
	path, _ = main.start(t, c, "claims="+asMei)
	finishOIDC(t, c, without(path), oidcDest)
}

func TestTakeoverByAddress(t *testing.T) {
	s := newSite(t)
	main, partners := twoProviders(t, s)
	ada := s.signIn("ada@example.com")
	ada.want(200, "POST", peoplePath, `{"name":"Kim","email":"kim@example.com","administrator":false}`)
	ada.want(200, "POST", peoplePath, `{"name":"Root","email":"root@example.com","administrator":true}`)

	// Mei has a password, so only the main provider links her by address.
	partners.signIn(t, s, asMei, noAccount)
	partners.signIn(t, s, `{"sub":"ada","email":"ada@example.com"}`, noAccount)
	main.signIn(t, s, asMei, oidcDest)
	partners.signIn(t, s, asMei, noAccount)
	equal(t, "Mei's links", s.links(s.mei), "mei")

	// Without one, the first link that works decides.
	const kim = `{"sub":"kim","email":"kim@example.com"}`
	id := number(partners.signIn(t, s, kim, oidcDest).want(200, "GET", "/whisperwell/1/me", "").at("userId"))
	main.signIn(t, s, kim, noAccount)
	equal(t, "Kim's links", s.links(id), "kim")

	// A new administrator is worth more care.
	const root = `{"sub":"root","email":"root@example.com"}`
	partners.signIn(t, s, root, noAccount)
	main.signIn(t, s, root, oidcDest)

	// A link to a provider that is gone still protects the account.
	s.exec("UPDATE oidc_links SET issuer = 'https://former.example.org' WHERE user_id = $1", id)
	main.signIn(t, s, kim, noAccount)
	partners.signIn(t, s, kim, noAccount)

	// Someone deactivated stays out, whichever way they try.
	s.exec("DELETE FROM oidc_links WHERE user_id = $1", id)
	s.deactivate(id)
	partners.signIn(t, s, kim, refused+"inactive")
}

func TestFirstLinkThroughBothAtOnce(t *testing.T) {
	s := newSite(t)
	main, partners := twoProviders(t, s)
	s.signIn("ada@example.com").want(200, "POST", peoplePath, `{"name":"Kim","email":"kim@example.com","administrator":false}`)
	results := make(chan string, 2)
	for _, p := range []*fakeIssuer{main, partners} {
		c := s.anonymous()
		path, _ := p.start(t, c, `claims={"sub":"kim","email":"kim@example.com"}`)
		go func() {
			res, err := c.http.Get(s.url + path)
			if err != nil {
				results <- err.Error()
				return
			}
			_ = res.Body.Close()
			results <- res.Header.Get("Location")
		}()
	}
	got := []string{<-results, <-results}
	slices.Sort(got)
	equal(t, "one of them", strings.Join(got, " "), oidcDest+" "+noAccount)
}

func TestDomainsNameProviders(t *testing.T) {
	s := newSite(t)
	main, partners := twoProviders(t, s)
	ada := s.signIn("ada@example.com")
	ada.want(200, "POST", peoplePath, `{"name":"Kim","email":"kim@example.com","administrator":false}`)
	domains := func(pairs string) string { return `{"passwords":true,"accountDomains":[` + pairs + `]}` }
	const own, theirs = `{"domain":"example.com","provider":"main"}`, `{"domain":"example.org","provider":"partners"}`
	ada.want(400, "PUT", settingsPath, domains(`{"domain":"example.com","provider":"other"}`))
	ada.want(400, "PUT", settingsPath, domains(`{"domain":"example.com"}`))
	ada.want(204, "PUT", settingsPath, domains(own+","+theirs))

	// Each makes accounts in its own domain only, and links nobody in the other's.
	const kim, rosa, noam = `{"sub":"kim","email":"kim@Example.com"}`, `{"sub":"rosa","email":"rosa@example.org"}`, `{"sub":"noam","email":"noam@example.com"}`
	partners.signIn(t, s, noam, noAccount)
	partners.signIn(t, s, kim, noAccount)
	main.signIn(t, s, rosa, noAccount)
	main.signIn(t, s, noam, oidcDest)
	main.signIn(t, s, kim, oidcDest)
	partners.signIn(t, s, rosa, oidcDest)

	// While partners isn't set up, its entry can stay, but no new one can name it.
	s.serve(main)
	ada = s.signIn("ada@example.com")
	ada.want(204, "PUT", settingsPath, domains(own+","+theirs))
	ada.want(204, "PUT", settingsPath, domains(own))
	ada.want(400, "PUT", settingsPath, domains(own+","+theirs))
}

func TestLinkSecondProvider(t *testing.T) {
	s := newSite(t)
	main, partners := twoProviders(t, s)
	mei := s.signIn("mei@example.com")
	body := fmt.Sprintf(`{"provider":"partners","current":%q}`, password)

	s.anonymous().want(401, "POST", ownLink, body)
	mei.want(404, "POST", ownLink, strings.Replace(body, "partners", "other", 1))
	partners.down.Store(true)
	mei.want(503, "POST", ownLink, body)
	partners.down.Store(false)
	mei.want(400, "POST", ownLink, `{"provider":"partners","current":"wrong"}`)
	mei.want(400, "POST", ownLink, `{"provider":"partners"}`)
	// Another site can't start it.
	mei.header.Set("Sec-Fetch-Site", "cross-site")
	mei.want(403, "POST", ownLink, body)
	mei.header.Del("Sec-Fetch-Site")
	token := mei.want(201, "POST", "/whisperwell/1/tokens", `{"name":"Script"}`).at("token").(string)
	s.withToken("mei@example.com", token).want(403, "POST", ownLink, body)

	// The address at the provider doesn't matter, not even if it isn't verified.
	const other = `claims={"sub":"m","email":"someone@example.org","email_verified":false}`
	path := partners.link(t, mei, other)
	lands(t, mei, path, "/account")
	lands(t, mei, path, refused+"expired") // the cookie is gone
	info := mei.want(200, "GET", ownLink, "")
	equal(t, "main", info.at("links", 0, "linked"), false)
	equal(t, "partners", info.at("links", 1, "linked"), true)
	mei.want(409, "POST", ownLink, body)
	signedIn := partners.signIn(t, s, `{"sub":"m","email":"someone@example.org"}`, oidcDest)
	equal(t, "Mei", signedIn.want(200, "GET", "/whisperwell/1/me", "").at("userId"), s.mei)
	lands(t, mei, main.link(t, mei, "claims="+asMei), "/account")
	equal(t, "both", s.links(s.mei), "m mei")

	// One identity opens one account.
	ada := s.signIn("ada@example.com")
	lands(t, ada, partners.link(t, ada, other), linkFailed+"taken")
	equal(t, "Ada has no link", s.links(s.ada), "")
	lands(t, ada, partners.link(t, ada, "nonce"), linkFailed+"refused")
	path = partners.link(t, ada, "normal")
	lands(t, ada, main.callback()+"?"+strings.SplitN(path, "?", 2)[1], linkFailed+"refused")
}

func TestLinkNeedsTheSameSession(t *testing.T) {
	s := newSite(t)
	_, partners := twoProviders(t, s)
	const identity = `claims={"sub":"x"}`
	attempt := func(c *client) (string, *http.Cookie) {
		path := partners.link(t, c, identity)
		u, _ := url.Parse(s.url + callback)
		for _, cookie := range c.http.Jar.Cookies(u) {
			if cookie.Name == "whisperwell_oidc" {
				return path, cookie
			}
		}
		t.Fatal("no attempt cookie")
		return "", nil
	}
	// Someone else's browser, with a session of its own or without one.
	for _, other := range []*client{s.anonymous(), s.signIn("ada@example.com")} {
		path, cookie := attempt(s.signIn("mei@example.com"))
		u, _ := url.Parse(s.url + callback)
		other.http.Jar.SetCookies(u, []*http.Cookie{{Name: cookie.Name, Value: cookie.Value, Path: callback}})
		lands(t, other, path, linkFailed+"expired")
	}
	// The session ended meanwhile, or the account.
	mei := s.signIn("mei@example.com")
	path, _ := attempt(mei)
	s.exec("DELETE FROM sessions WHERE user_id = $1", s.mei)
	lands(t, mei, path, linkFailed+"expired")
	mei = s.signIn("mei@example.com")
	path, _ = attempt(mei)
	s.exec("UPDATE users SET active = false WHERE user_id = $1", s.mei)
	lands(t, mei, path, linkFailed+"expired")
	equal(t, "Mei", s.links(s.mei), "")
	equal(t, "Ada", s.links(s.ada), "")

	// An attempt to sign in never adds a link, whoever is signed in.
	ada := s.signIn("ada@example.com")
	start, _ := partners.start(t, ada, identity)
	lands(t, ada, start, noAccount)
	equal(t, "no link", s.links(s.ada), "")
}

func TestUnlinkOneOfSeveral(t *testing.T) {
	s := newSite(t)
	main, partners := twoProviders(t, s)
	s.signIn("ada@example.com").want(200, "POST", peoplePath, `{"name":"Kim","email":"kim@example.com","administrator":false}`)
	kim := main.signIn(t, s, `{"sub":"kim","email":"kim@example.com"}`, oidcDest)
	id := number(kim.want(200, "GET", "/whisperwell/1/me", "").at("userId"))
	const first, second = `{"provider":"main"}`, `{"provider":"partners"}`
	kim.want(409, "DELETE", ownLink, first)

	// Without a password, the session from the provider is enough to add another.
	lands(t, kim, partners.link(t, kim, `claims={"sub":"k"}`), "/account")
	other := partners.signIn(t, s, `{"sub":"k"}`, oidcDest)
	kim.want(204, "DELETE", ownLink, first)
	other.want(401, "GET", ownLink, "")
	kim.want(409, "DELETE", ownLink, second)
	kim.want(404, "DELETE", ownLink, first)
	equal(t, "one left", s.links(id), "k")
	main.signIn(t, s, `{"sub":"kim","email":"kim@example.com"}`, noAccount)

	// A link to a provider that is gone doesn't count as a way in, but can go.
	const former = "https://former.example.org"
	s.exec("INSERT INTO oidc_links VALUES ($1, 'f', $2)", former, id)
	kim.want(409, "DELETE", ownLink, second)
	info := kim.want(200, "GET", ownLink, "")
	equal(t, "former", info.at("links", 2, "name"), former)
	equal(t, "former works", info.at("links", 2, "available"), false)
	kim.want(204, "DELETE", ownLink, `{"provider":"`+former+`"}`)

	// Both at once: one must stay.
	lands(t, kim, main.link(t, kim, `claims={"sub":"kim"}`), "/account")
	results := make(chan int, 2)
	for _, body := range []string{first, second} {
		go func() {
			status, err := kim.send("DELETE", ownLink, body)
			if err != nil {
				t.Error(err)
			}
			results <- status
		}()
	}
	equal(t, "one refused", <-results+<-results, 204+409)

	// With a password that works, all of them can go.
	mei := main.signIn(t, s, asMei, oidcDest)
	mei.want(400, "DELETE", ownLink, first)
	mei.want(204, "DELETE", ownLink, fmt.Sprintf(`{"provider":"main","current":%q}`, password))
	equal(t, "none", s.links(s.mei), "")
}

func TestUnlinkWithPasswordsOff(t *testing.T) {
	s := newSite(t)
	main, partners := twoProviders(t, s)
	ada := main.signIn(t, s, `{"sub":"ada","email":"ada@example.com"}`, oidcDest)
	lands(t, ada, partners.link(t, ada, `claims={"sub":"a"}`), "/account")
	// Any provider that is set up shows that signing in works without passwords.
	ada = partners.signIn(t, s, `{"sub":"a"}`, oidcDest)
	ada.want(204, "PUT", settingsPath, `{"passwords":false,"accountDomains":[]}`)
	ada.want(204, "DELETE", ownLink, `{"provider":"main"}`)
	ada.want(403, "DELETE", ownLink, `{"provider":"partners"}`)
	// Nobody needs the old password to add a link again.
	lands(t, ada, main.link(t, ada, `claims={"sub":"ada"}`), "/account")

	// Administrators remove all links of someone else.
	s.exec("INSERT INTO oidc_links VALUES ($1, 'mei', $2), ($3, 'm', $2)", main.url, s.mei, partners.url)
	equal(t, "flag", ada.want(200, "GET", peoplePath+"?query=Mei", "").at("values", 0, "oidcLinked"), true)
	ada.want(204, "DELETE", peoplePath+"/"+s.mei+"/oidc-link", "")
	equal(t, "removed", s.links(s.mei), "")

	// The command is the way back when no provider is left.
	s.serve()
	signIn := fmt.Sprintf(`{"email":"ada@example.com","password":%q}`, password)
	s.anonymous().want(403, "POST", sessionPath, signIn)
	if err := auth.AllowPasswords(t.Context(), s.db); err != nil {
		t.Fatal(err)
	}
	s.anonymous().want(200, "POST", sessionPath, signIn)
}

// The session goes on after its link was removed, but shows no way back in any more.
func TestPasswordsStayWithoutALink(t *testing.T) {
	s := newSite(t)
	main, _ := twoProviders(t, s)
	ada := main.signIn(t, s, `{"sub":"ada","email":"ada@example.com"}`, oidcDest)
	equal(t, "linked", ada.want(200, "GET", settingsPath, "").at("viaProvider"), true)
	ada.want(204, "DELETE", ownLink, fmt.Sprintf(`{"provider":"main","current":%q}`, password))
	equal(t, "link removed", ada.want(200, "GET", settingsPath, "").at("viaProvider"), false)
	ada.want(409, "PUT", settingsPath, `{"passwords":false,"accountDomains":[]}`)
}

func TestOneProviderDecidesGroups(t *testing.T) {
	s, ada, _, _, noamID := newPeopleSite(t)
	main, partners := twoProviders(t, s)
	id := s.newGroup(ada, "Support")
	in := func() bool {
		t.Helper()
		var is bool
		if err := s.db.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM group_members WHERE group_id = $1 AND user_id = $2)", id, noamID).Scan(&is); err != nil {
			t.Fatal(err)
		}
		return is
	}
	admin := func() (is bool) {
		t.Helper()
		if err := s.db.QueryRow(t.Context(), "SELECT administrator FROM users WHERE user_id = $1", noamID).Scan(&is); err != nil {
			t.Fatal(err)
		}
		return is
	}
	s.exec("INSERT INTO oidc_links VALUES ($1, 'one', $2)", partners.url, noamID)
	equal(t, "main at first", ada.want(200, "GET", settingsPath, "").at("groupsProvider"), "main")
	ada.want(204, "PUT", settingsPath, mapped("Team", id))
	ada.want(204, "PUT", settingsPath, admins(`"Root"`))
	const all, none = `{"groups":["Team","Root"]}`, `{"groups":[]}`

	partners.signIn(t, s, all, oidcDest)
	equal(t, "partners can't add", in() || admin(), false)
	s.exec("INSERT INTO oidc_links VALUES ($1, 'one', $2)", main.url, noamID)
	main.signIn(t, s, all, oidcDest)
	equal(t, "main adds", in() && admin(), true)
	partners.signIn(t, s, none, oidcDest)
	equal(t, "partners can't remove", in() && admin(), true)

	choose := func(id string) string {
		return `{"passwords":true,"accountDomains":[],"groupsProvider":"` + id + `"}`
	}
	ada.want(400, "PUT", settingsPath, choose("other"))
	ada.want(400, "PUT", settingsPath, choose(""))
	ada.want(204, "PUT", settingsPath, choose("partners"))
	main.signIn(t, s, none, oidcDest)
	equal(t, "main no longer removes", in() && admin(), true)
	partners.signIn(t, s, none, oidcDest)
	equal(t, "partners removes", in() || admin(), false)

	// Without the chosen provider nobody decides, and the choice stays.
	partners.signIn(t, s, all, oidcDest)
	s.serve(main)
	main.signIn(t, s, none, oidcDest)
	equal(t, "nobody decides", in() && admin(), true)
	ada = s.signIn("ada@example.com")
	equal(t, "still chosen", ada.want(200, "GET", settingsPath, "").at("groupsProvider"), "partners")
	ada.want(204, "PUT", settingsPath, choose("partners"))
}

func TestLastAdministratorWithSeveralProviders(t *testing.T) {
	s := newSite(t)
	noam := s.addUser("noam@example.com", "Noam Levy", true)
	main, partners := twoProviders(t, s)
	s.signIn("ada@example.com").want(204, "PUT", settingsPath, admins(`"Root"`))
	s.exec("UPDATE users SET password_hash = '' WHERE user_id = $1", s.ada)
	is := func() (admin bool) {
		t.Helper()
		if err := s.db.QueryRow(t.Context(), "SELECT administrator FROM users WHERE user_id = $1", noam).Scan(&admin); err != nil {
			t.Fatal(err)
		}
		return admin
	}
	s.exec("INSERT INTO oidc_links VALUES ($1, 'ada', $2)", partners.url, s.ada)
	// Ada can only come through partners, which isn't set up for a moment.
	s.serve(main)
	main.signIn(t, s, `{"groups":[]}`, oidcDest)
	equal(t, "Ada can't sign in", is(), true)
	s.serve(main, partners)
	main.signIn(t, s, `{"groups":[]}`, oidcDest)
	equal(t, "Ada can", is(), false)
}

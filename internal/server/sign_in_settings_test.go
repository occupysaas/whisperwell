package server

import (
	"fmt"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

const (
	settingsPath = "/whisperwell/1/sign-in-settings"
	sessionPath  = "/whisperwell/1/session"
	oidcDest     = "/channels?x=1#top"
)

func TestAccountsFromProvider(t *testing.T) {
	s := newSite(t)
	p := newIssuer(t, s)
	ada := s.signIn("ada@example.com")
	try := func(scenario, want string) *client {
		t.Helper()
		c := s.anonymous()
		path, _ := p.start(t, c, scenario)
		finishOIDC(t, c, path, want)
		return c
	}
	equal(t, "off at first", len(ada.want(200, "GET", settingsPath, "").at("accountDomains").([]any)), 0)
	try("new", refused+"no-account")

	s.anonymous().want(401, "GET", settingsPath, "")
	mei := s.signIn("mei@example.com")
	mei.want(403, "GET", settingsPath, "")
	mei.want(403, "PUT", settingsPath, `{"passwords":true,"accountDomains":[{"domain":"example.com","provider":"main"}]}`)
	for _, bad := range []string{"", "localhost", "a@example.com", "*.example.com", "exa mple.com", "[127.0.0.1]"} {
		ada.want(400, "PUT", settingsPath, fmt.Sprintf(`{"passwords":true,"accountDomains":[{"domain":%q,"provider":"main"}]}`, bad))
	}
	ada.want(204, "PUT", settingsPath, `{"passwords":true,"accountDomains":[{"domain":" Example.COM ","provider":"main"},{"domain":"example.com","provider":"main"}]}`)
	domains := ada.want(200, "GET", settingsPath, "").at("accountDomains").([]any)
	equal(t, "cleaned", fmt.Sprint(domains), "[map[domain:example.com provider:main]]")

	try("new-unverified", refused+"unverified")
	try("new-subdomain", refused+"no-account")
	me := try("new", oidcDest).want(200, "GET", "/whisperwell/1/me", "")
	equal(t, "name", me.at("displayName"), "Rosa Martín")
	person := ada.want(200, "GET", peoplePath+"?query=rosa", "")
	equal(t, "standard account", person.at("values", 0, "role"), 400.0)
	equal(t, "linked", person.at("values", 0, "providers", 0) != nil, true)
	equal(t, "same account again", try("new", oidcDest).want(200, "GET", "/whisperwell/1/me", "").at("userId"), me.at("userId"))
	equal(t, "name from the address", try("new-nameless", oidcDest).want(200, "GET", "/whisperwell/1/me", "").at("displayName"), "kim")

	// Someone deactivated doesn't get another account.
	ada.zulip(200, "DELETE", "/users/"+number(me.at("userId")), "")
	ada.want(204, "DELETE", peoplePath+"/"+number(me.at("userId"))+"/oidc-link", "")
	try("new", refused+"inactive")
}

func TestNewAccountInTwoTabs(t *testing.T) {
	s := newSite(t)
	p := newIssuer(t, s)
	s.signIn("ada@example.com").want(204, "PUT", settingsPath, `{"passwords":true,"accountDomains":[{"domain":"example.com","provider":"main"}]}`)
	results := make(chan string, 2)
	for range 2 {
		c := s.anonymous()
		path, _ := p.start(t, c, "new")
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
	equal(t, "one", <-results, oidcDest)
	equal(t, "other", <-results, oidcDest)
}

func TestPasswordsOff(t *testing.T) {
	s := newSite(t)
	noam := s.addUser("noam@example.com", "Noam Levy", auth.Administrator)
	p := newIssuer(t, s)
	ada := s.signIn("ada@example.com")
	token := ada.want(201, "POST", "/whisperwell/1/tokens", `{"name":"Script"}`).at("token").(string)
	link := ada.want(200, "POST", peoplePath+"/"+s.mei+"/link", "").at("token").(string)
	const off = `{"passwords":false,"accountDomains":[]}`
	ada.want(409, "PUT", settingsPath, off)
	equal(t, "still on", s.anonymous().want(200, "GET", oidcPath, "").at("passwords"), true)

	admin := s.anonymous()
	path, _ := p.start(t, admin, "normal")
	finishOIDC(t, admin, path, oidcDest)
	equal(t, "came through the provider", admin.want(200, "GET", settingsPath, "").at("viaProvider"), true)
	admin.want(400, "PUT", settingsPath, off) // Ada, the only owner, needs a password
	s.exec("INSERT INTO oidc_links VALUES ($1, 'ada', $2)", p.url, s.ada)
	admin.want(204, "PUT", settingsPath, off)
	admin.want(204, "PUT", settingsPath, off)

	equal(t, "off", s.anonymous().want(200, "GET", oidcPath, "").at("passwords"), false)
	ada.want(401, "GET", "/whisperwell/1/me", "")
	s.withToken("ada@example.com", token).want(200, "GET", "/whisperwell/1/me", "")
	signIn := fmt.Sprintf(`{"email":"ada@example.com","password":%q}`, password)
	s.anonymous().want(403, "POST", sessionPath, signIn)
	s.anonymous().want(403, "POST", sessionPath, `{"email":"ada@example.com","password":"wrong"}`)
	reset := fmt.Sprintf(`{"token":%q,"password":"another long password"}`, link)
	s.anonymous().want(403, "POST", "/whisperwell/1/password", reset)
	admin.want(403, "PUT", "/whisperwell/1/password", fmt.Sprintf(`{"current":%q,"password":"another long password"}`, password))
	admin.want(403, "DELETE", ownLink, fmt.Sprintf(`{"current":%q}`, password))
	admin.want(403, "POST", peoplePath+"/"+noam+"/link", "")
	equal(t, "no link", admin.want(200, "POST", peoplePath, `{"name":"Kim","email":"kim@example.com"}`).at("token"), "")

	if err := auth.AllowPasswords(t.Context(), s.db); err != nil {
		t.Fatal(err)
	}
	s.anonymous().want(200, "POST", sessionPath, signIn)
	s.anonymous().want(400, "POST", "/whisperwell/1/password", reset) // old links are gone
}

func TestPasswordsOffWithoutProvider(t *testing.T) {
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	settings := ada.want(200, "GET", settingsPath, "")
	equal(t, "provider", len(settings.at("providers").([]any)), 0)
	equal(t, "via provider", settings.at("viaProvider"), false)
	ada.want(409, "PUT", settingsPath, `{"passwords":false,"accountDomains":[]}`)
}

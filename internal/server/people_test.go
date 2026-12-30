package server

import (
	"fmt"
	"strings"
	"testing"
)

const peoplePath = "/whisperwell/1/people"
const passwordPath = "/whisperwell/1/password"

func TestPeople(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	account := peoplePath + "/" + s.mei
	for _, op := range [][2]string{{"GET", peoplePath}, {"POST", peoplePath}, {"PUT", account}, {"POST", account + "/link"}} {
		mei.want(403, op[0], op[1], "{}")
	}
	ada.want(400, "POST", peoplePath, `{"name":"Ada","email":"bad"}`)
	ada.want(400, "POST", peoplePath, `{"name":"Ada","email":"ADA@example.com"}`)
	ada.want(400, "PUT", account, "{}")
	ada.want(404, "PUT", peoplePath+"/missing", `{"active":false}`)
	page := ada.want(200, "GET", peoplePath+"?startAt=1&maxResults=1", "")
	equal(t, "page", page.at("values", 0, "user", "userId"), s.mei)
	equal(t, "total", page.at("total"), 3.0)
	equal(t, "largest page", ada.want(200, "GET", peoplePath+"?maxResults=5000", "").at("maxResults"), 100.0)
	equal(t, "nobody", len(ada.want(200, "GET", peoplePath+"?query=nobody", "").at("values").([]any)), 0)
	ada.want(400, "GET", peoplePath+"?startAt=-1", "")
	token := mei.want(201, "POST", "/whisperwell/1/tokens", `{"name":"Demo"}`).at("token").(string)
	script := s.withToken("mei@example.com", token)
	ada.want(204, "PUT", account, `{"active":false}`)
	equal(t, "inactive", ada.want(200, "GET", peoplePath+"?query=MEI", "").at("values", 0, "user", "active"), false)
	ada.want(404, "POST", account+"/link", "")
	ada.want(204, "PUT", account, `{"active":true,"administrator":true}`)
	for _, c := range []*client{mei, script} {
		c.want(401, "GET", "/whisperwell/1/me", "")
	}
	s.signIn("mei@example.com").want(200, "GET", peoplePath, "")
}

func TestPasswordLinks(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	reset := func(status int, token, value string) {
		s.anonymous().want(status, "POST", passwordPath, fmt.Sprintf(`{"token":%q,"password":%q}`, token, value))
	}
	token := ada.want(200, "POST", peoplePath, `{"name":"Noam Levy","email":"noam@example.com","administrator":false}`).at("token").(string)
	reset(400, token, strings.Repeat("a", 11))
	reset(400, token, strings.Repeat("a", 129))
	reset(204, token, password)
	reset(400, token, password)
	s.signIn("noam@example.com")
	link := func() string { return ada.want(200, "POST", peoplePath+"/"+s.mei+"/link", "").at("token").(string) }
	old, next := link(), link()
	reset(400, old, password)
	if _, err := s.db.Exec(t.Context(), "UPDATE users SET reset_until=now() WHERE user_id=$1", s.mei); err != nil {
		t.Fatal(err)
	}
	reset(400, next, password)
	// Even simultaneous submissions can only consume the link once.
	body := fmt.Sprintf(`{"token":%q,"password":%q}`, link(), password)
	results := make(chan int, 2)
	for range 2 {
		go func() {
			status, err := s.anonymous().send("POST", passwordPath, body)
			if err != nil {
				t.Error(err)
			}
			results <- status
		}()
	}
	a, b := <-results, <-results
	if !(a == 204 && b == 400 || a == 400 && b == 204) {
		t.Fatalf("got %d and %d for one link", a, b)
	}
	mei.want(401, "GET", "/whisperwell/1/me", "")
	mei, other := s.signIn("mei@example.com"), s.signIn("mei@example.com")
	old = link()
	mei.want(400, "PUT", passwordPath, `{"current":"wrong","password":"`+password+`"}`)
	mei.want(204, "PUT", passwordPath, `{"current":"`+password+`","password":"`+strings.Repeat("א", 12)+`"}`)
	reset(400, old, password)
	mei.want(200, "GET", "/whisperwell/1/me", "")
	other.want(401, "GET", "/whisperwell/1/me", "")
}

func TestLastAdministrator(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	ada.want(400, "PUT", peoplePath+"/"+s.ada, `{"active":false}`)
	ada.want(400, "PUT", peoplePath+"/"+s.ada, `{"administrator":false}`)
	ada.want(204, "PUT", peoplePath+"/"+s.mei, `{"administrator":true}`)
	results := make(chan int, 2)
	change := func(c *client, id, body string) {
		status, err := c.send("PUT", peoplePath+"/"+id, body)
		if err != nil {
			t.Error(err)
		}
		results <- status
	}
	go change(ada, s.ada, `{"administrator":false}`)
	go change(mei, s.mei, `{"active":false}`)
	a, b := <-results, <-results
	if !(a == 204 && b == 400 || a == 400 && b == 204) {
		t.Fatalf("got %d and %d, want one success and one refusal", a, b)
	}
}

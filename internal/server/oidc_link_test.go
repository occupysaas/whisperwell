package server

import (
	"fmt"
	"testing"

	"github.com/occupysaas/whisperwell/internal/auth"
)

const ownLink = oidcPath + "/link"

func TestOIDCLink(t *testing.T) {
	s := newSite(t)
	p := newIssuer(t, s)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	other := s.signIn("mei@example.com")
	remove := peoplePath + "/" + s.mei + "/oidc-link"
	if _, err := s.db.Exec(t.Context(), "INSERT INTO oidc_links(issuer,subject,user_id) VALUES ($1,$2,$3)", p.url, "private", s.mei); err != nil {
		t.Fatal(err)
	}
	s.anonymous().want(401, "GET", ownLink, "")
	mei.want(403, "GET", peoplePath, "")
	mei.want(403, "DELETE", remove, "")
	ada.want(403, "DELETE", peoplePath+"/"+s.ada+"/oidc-link", "")
	ada.want(404, "DELETE", peoplePath+"/missing/oidc-link", "")
	token := ada.want(201, "POST", "/whisperwell/1/tokens", `{"name":"Demo","current":"`+password+`"}`).at("token").(string)
	script := s.withToken("ada@example.com", token)
	script.want(403, "GET", ownLink, "")
	script.want(403, "DELETE", ownLink, "{}")
	script.want(403, "DELETE", remove, "")
	person := ada.want(200, "GET", peoplePath+"?query=Mei", "")
	equal(t, "admin flag", person.at("values", 0, "providers", 0) != nil, true)
	equal(t, "person fields", len(person.at("values", 0).(map[string]any)), 3)
	equal(t, "public user", mei.want(200, "GET", "/whisperwell/1/me", "").at("oidcLinked"), nil)
	info := mei.want(200, "GET", ownLink, "")
	equal(t, "linked", info.at("links", 0, "linked"), true)
	equal(t, "password", info.at("hasPassword"), true)
	equal(t, "no subject", len(info.at("links", 0).(map[string]any)), 4)
	mei.want(400, "DELETE", ownLink, "{")
	mei.want(400, "DELETE", ownLink, `{"current":"wrong"}`)
	other.want(200, "GET", ownLink, "")
	body := fmt.Sprintf(`{"current":%q}`, password)
	mei.want(204, "DELETE", ownLink, body)
	equal(t, "removed", mei.want(200, "GET", ownLink, "").at("links", 0, "linked"), false)
	other.want(401, "GET", ownLink, "")
	mei.want(404, "DELETE", ownLink, body)
	ada.want(404, "DELETE", remove, "")
}

func TestOIDCLinkWithoutPassword(t *testing.T) {
	s := newSite(t)
	p := newIssuer(t, s)
	ada := s.signIn("ada@example.com")
	s.addBare("noam@example.com", "Noam Levy", auth.Member)
	noam := s.anonymous()
	path, _ := p.start(t, noam, "normal")
	finishOIDC(t, noam, path, "/channels?x=1#top")
	id := number(noam.want(200, "GET", "/whisperwell/1/me", "").at("userId"))
	ada.want(200, "POST", peoplePath+"/"+id+"/link", "")
	equal(t, "reset pending", noam.want(200, "GET", ownLink, "").at("hasPassword"), false)
	noam.want(409, "DELETE", ownLink, `{"current":""}`)
	if _, err := s.db.Exec(t.Context(), "UPDATE users SET password_hash = $1 WHERE user_id = $2", "invalid", id); err != nil {
		t.Fatal(err)
	}
	equal(t, "invalid hash", noam.want(200, "GET", ownLink, "").at("hasPassword"), false)
	noam.want(409, "DELETE", ownLink, `{"current":"wrong"}`)
	noam.want(201, "POST", "/whisperwell/1/tokens", `{"name":"Demo"}`)
	ada.want(204, "DELETE", peoplePath+"/"+id+"/oidc-link", "")
	equal(t, "keys ended", s.count("SELECT count(*) FROM api_tokens"), 0)
	noam.want(401, "GET", ownLink, "")
	equal(t, "providers after removal", len(ada.want(200, "GET", peoplePath+"?query=Noam", "").at("values", 0, "providers").([]any)), 0)
}

func TestOIDCUnlinkDuringPasswordReset(t *testing.T) {
	s := newSite(t)
	p := newIssuer(t, s)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	if _, err := s.db.Exec(t.Context(), "INSERT INTO oidc_links(issuer,subject,user_id) VALUES ($1,$2,$3)", p.url, "private", s.mei); err != nil {
		t.Fatal(err)
	}
	token := ada.want(200, "POST", peoplePath+"/"+s.mei+"/link", "").at("token")
	// Reset to the same password. If the reset wins, even a matching
	// password cannot authorize removal with the revoked session.
	result := make(chan int, 1)
	go func() {
		status, err := mei.send("DELETE", ownLink, fmt.Sprintf(`{"current":%q}`, password))
		if err != nil {
			t.Error(err)
		}
		result <- status
	}()
	s.anonymous().want(204, "POST", passwordPath, fmt.Sprintf(`{"token":%q,"password":%q}`, token, password))
	status := <-result
	if status != 204 && status != 401 {
		t.Fatalf("unlink returned %d", status)
	}
	mei.want(401, "GET", ownLink, "")
	info := s.signIn("mei@example.com").want(200, "GET", ownLink, "")
	equal(t, "only an authorized removal deletes the link", info.at("links", 0, "linked"), status == 401)
}

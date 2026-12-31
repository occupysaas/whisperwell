package server

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/mail/mailtest"
)

const (
	invites  = "/invites"
	joinPath = "/whisperwell/1/join"
	lookPath = joinPath + "/look"
)

var joinToken = regexp.MustCompile(`/join#([A-Z2-7]+)`)

// invite asks for invitations by email and wants this status.
func (c *client) invite(status int, addresses string, more ...string) reply {
	c.site.t.Helper()
	return c.zulip(status, "POST", invites, strings.Join(append([]string{form("invitee_emails", addresses), "stream_ids=[]"}, more...), "&"))
}

// invitation returns the number of the open invitation to an address.
func (s *site) invitation(email string) string {
	s.t.Helper()
	return s.one("SELECT max(invitation_id)::text FROM invitations WHERE email = $1 AND status = 'open'", email)
}

func (c *client) copyLink(id string) string {
	c.site.t.Helper()
	return c.want(200, "POST", "/whisperwell/1/invitation/"+id+"/link", "").at("token").(string)
}

func joining(token, name string) string {
	return fmt.Sprintf(`{"token":%q,"name":%q,"password":%q}`, token, name, password)
}

func holding(token string) string { return fmt.Sprintf(`{"token":%q}`, token) }

// sentTo waits for message n and returns the secret in it.
func sentTo(t *testing.T, smtp *mailtest.Server, n int, email string) string {
	t.Helper()
	for range 200 {
		if len(smtp.Messages()) > n {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	found := joinToken.FindStringSubmatch(text(t, smtp, n))
	if found == nil {
		t.Fatalf("no link in %s", text(t, smtp, n))
	}
	equal(t, "reader", smtp.Messages()[n].To, email)
	return found[1]
}

func (c *client) invited() string {
	c.site.t.Helper()
	out := []string{}
	for _, i := range c.zulip(200, "GET", invites, "").at("invites").([]any) {
		one := i.(map[string]any)
		out = append(out, fmt.Sprint(one["email"], " ", one["invited_as"]))
	}
	return strings.Join(out, ", ")
}

func TestInviteByEmail(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	smtp, _ := withMail(s)
	mei := s.signIn("mei@example.com")
	group := s.newGroup(mei, "Crew")
	mei.invite(200, "Rosa Lima <Rosa@example.com>", "group_ids=["+group+"]")
	token := sentTo(t, smtp, 0, "Rosa@example.com")
	equal(t, "no account yet", s.count("SELECT count(*) FROM users WHERE email = 'rosa@example.com'"), 0)
	equal(t, "the secret is saved", s.count("SELECT count(*) FROM invitations WHERE token IS NOT NULL"), 0)

	stranger := s.anonymous()
	about := stranger.want(200, "POST", lookPath, holding(token))
	equal(t, "address", about.at("email"), "rosa@example.com")
	equal(t, "name", about.at("name"), "Rosa Lima")
	equal(t, "inviter", about.at("inviter"), "Mei Tanaka")
	stranger.want(400, "POST", joinPath, joining(token, " "))
	stranger.want(400, "POST", joinPath, `{"token":"`+token+`","name":"Rosa","password":"short"}`)
	stranger.want(400, "POST", joinPath+"/address", `{"token":"`+token+`","email":"kim@example.com"}`)
	stranger.want(204, "POST", joinPath, joining(token, "Rosa L."))
	me := stranger.want(200, "GET", "/whisperwell/1/me", "")
	equal(t, "name", me.at("displayName"), "Rosa L.")
	rosa := number(me.at("userId"))
	equal(t, "groups", s.groupsOf(rosa), "Crew")
	equal(t, "role", s.one("SELECT role::text FROM users WHERE user_id = $1", rosa), "400")
	for _, path := range []string{joinPath, lookPath} {
		s.anonymous().want(400, "POST", path, joining(token, "Again"))
	}
	equal(t, "history", s.one(`SELECT string_agg(action || coalesce(' ' || (changes->0->>'changedTo'), ''), ', ' ORDER BY id) FROM audit_entries
		WHERE object_type = 'invitations' AND action = 'changed'`), "changed used")
	equal(t, "no address or secret in the history", s.count("SELECT count(*) FROM audit_entries WHERE object_type = 'invitations' AND changes::text ~* 'rosa|token'"), 0)
}

// Each role as each role.
func TestWhoInvitesAsWhat(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, _ := newPeopleSite(t)
	s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
	s.addUser("omar@example.com", "Omar Diaz", auth.Moderator)
	s.addUser("gus@example.com", "Gus Okafor", auth.Guest)
	n := 0
	for _, who := range []struct {
		c       *client
		allowed string
	}{{ada, "100 200 300 400 600"}, {s.signIn("ines@example.com"), "200 300 400 600"}, {s.signIn("omar@example.com"), "400 600"}, {mei, "400 600"}, {s.signIn("gus@example.com"), ""}} {
		for _, role := range []string{"100", "200", "300", "400", "600"} {
			n++
			status := 400
			if strings.Contains(who.allowed, role) {
				status = 200
			}
			who.c.invite(status, fmt.Sprintf("new%d@example.com", n), "invite_as="+role)
		}
	}
	ada.invite(400, "x@example.com", "invite_as=150")
	mei.invite(400, "x@example.com", "welcome_message_custom_text=Hi")
	ada.invite(200, "x@example.com", "welcome_message_custom_text="+strings.Repeat("é", 8000))
	ada.invite(400, "y@example.com", "welcome_message_custom_text="+strings.Repeat("é", 8001))
	ada.invite(400, "y@example.com", "welcome_message_custom_text=a%00b")
	ada.invite(400, "y@example.com", "welcome_message_custom_text="+strings.Repeat("`", 4000))
	s.signIn("gus@example.com").zulip(400, "GET", invites, "")
}

func TestInvitationsAreRefused(t *testing.T) {
	t.Parallel()
	s, ada, mei, _, noamID := newPeopleSite(t)
	s.deactivate(noamID)
	ada.invite(400, "")
	equal(t, "wrong", ada.invite(400, "kim@example.com\nbad").at("errors", 0, 1), "Invalid address.")
	equal(t, "nobody", s.count("SELECT count(*) FROM invitations"), 0)
	all := ada.invite(400, "mei@example.com, NOAM@example.com")
	equal(t, "nothing sent", all.at("sent_invitations"), false)
	equal(t, "deactivated", all.at("errors", 1, 2), true)
	some := ada.invite(400, "mei@example.com,kim@example.com,Kim@example.com")
	equal(t, "some sent", some.at("sent_invitations"), true)
	equal(t, "once", s.count("SELECT count(*) FROM invitations"), 1)
	ada.zulip(400, "POST", invites, "invitee_emails=x@example.com&stream_ids=[7]")
	for _, minutes := range []string{"0", "-5", "99999999999", "true"} {
		ada.invite(400, "x@example.com", "invite_expires_in_minutes="+minutes)
	}
	many := []string{}
	for n := range 101 {
		many = append(many, fmt.Sprintf("p%d@example.com", n))
	}
	ada.invite(400, strings.Join(many, ","))

	// Groups that the inviter can't add people to.
	hers := s.newGroup(ada, "Hers")
	old := s.newGroup(mei, "Old")
	mei.zulip(200, "POST", userGroups+"/"+old+"/deactivate", "")
	for _, id := range []string{hers, old, s.systemGroup("owners"), "999999"} {
		mei.invite(400, "x@example.com", "group_ids=["+id+"]")
	}
	equal(t, "still one", s.count("SELECT count(*) FROM invitations"), 1)
}

func TestInvitationExpires(t *testing.T) {
	t.Parallel()
	s, ada, _, _, _ := newPeopleSite(t)
	ada.invite(200, "kim@example.com")
	ada.invite(200, "rosa@example.com", "invite_expires_in_minutes=null")
	id := s.invitation("kim@example.com")
	equal(t, "10 days", s.one("SELECT round(extract(epoch FROM expires_at - created_at) / 86400)::text FROM invitations WHERE invitation_id = $1", id), "10")
	equal(t, "never", ada.zulip(200, "GET", invites, "").at("invites", 1, "expiry_date"), nil)
	token := ada.copyLink(id)
	s.exec("UPDATE invitations SET expires_at = now() - interval '1 second' WHERE invitation_id = $1", id)
	s.anonymous().want(400, "POST", lookPath, holding(token))
	s.anonymous().want(400, "POST", joinPath, joining(token, "Kim"))
	equal(t, "gone from the list", ada.invited(), "rosa@example.com 400")
	ada.zulip(400, "POST", invites+"/"+id+"/resend", "")
	ada.want(404, "POST", "/whisperwell/1/invitation/"+id+"/link", "")
}

// What the inviter may do is asked again when someone accepts.
func TestInviterLosesRights(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(s *site, ada *client, ines, group string){
		"role":        func(s *site, ada *client, ines, _ string) { ada.zulip(200, "PATCH", "/users/"+ines, "role=400") },
		"deactivated": func(s *site, ada *client, ines, _ string) { ada.zulip(200, "DELETE", "/users/"+ines, "") },
		"group": func(s *site, ada *client, ines, group string) {
			for _, setting := range []string{"can_add_members_group", "can_manage_group"} {
				ada.zulip(200, "PATCH", userGroups+"/"+group, form(setting, `{"new":`+s.systemGroup("nobody")+`}`))
			}
		},
		"group deactivated": func(s *site, ada *client, ines, group string) {
			ada.zulip(200, "POST", userGroups+"/"+group+"/deactivate", "")
		},
		"group of a provider": func(s *site, _ *client, _, group string) {
			s.exec("INSERT INTO provider_groups (provider_group, group_id) VALUES ('Team', $1)", group)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, ada, _, _, _ := newPeopleSite(t)
			inesID := s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
			ines := s.signIn("ines@example.com")
			group := s.newGroup(ines, "Crew")
			ines.invite(200, "kim@example.com", "invite_as=200", "group_ids=["+group+"]")
			token := ines.copyLink(s.invitation("kim@example.com"))
			s.anonymous().want(200, "POST", lookPath, holding(token))
			lose(s, ada, inesID, group)
			s.anonymous().want(400, "POST", lookPath, holding(token))
			s.anonymous().want(400, "POST", joinPath, joining(token, "Kim"))
			equal(t, "nobody new", s.count("SELECT count(*) FROM users WHERE email = 'kim@example.com'"), 0)
		})
	}
}

func TestInvitationsOfOwners(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	ada.zulip(200, "PATCH", "/users/"+noamID, "role=200")
	noam = s.signIn("noam@example.com")
	ada.invite(200, "boss@example.com", "invite_as=100")
	ada.invite(200, "kim@example.com")
	mei.invite(200, "rosa@example.com")
	boss, kim, rosa := s.invitation("boss@example.com"), s.invitation("kim@example.com"), s.invitation("rosa@example.com")
	equal(t, "owner sees", ada.invited(), "boss@example.com 100, kim@example.com 400, rosa@example.com 400")
	equal(t, "administrator sees", noam.invited(), "kim@example.com 400, rosa@example.com 400")
	equal(t, "member sees", mei.invited(), "rosa@example.com 400")
	noam.want(404, "POST", "/whisperwell/1/invitation/"+boss+"/link", "")
	noam.zulip(400, "POST", invites+"/"+boss+"/resend", "")
	equal(t, "message", noam.zulip(400, "DELETE", invites+"/"+boss, "").at("msg"), "Must be an organization owner")
	equal(t, "message", mei.zulip(400, "DELETE", invites+"/"+kim, "").at("msg"), "Must be an organization administrator")
	mei.want(403, "POST", "/whisperwell/1/invitation/"+rosa+"/link", "")
	mei.zulip(200, "DELETE", invites+"/"+rosa, "")
	mei.zulip(400, "DELETE", invites+"/"+rosa, "")
	noam.zulip(200, "DELETE", invites+"/"+kim, "")
	mei.zulip(400, "DELETE", invites+"/multiuse/"+boss, "")
}

// The link is enough to accept, so only someone who could give all of it gets it.
func TestCopyNeedsAllRights(t *testing.T) {
	t.Parallel()
	s, ada, _, _, noamID := newPeopleSite(t)
	group := s.newGroup(ada, "Secret")
	ada.zulip(200, "PATCH", "/users/"+noamID, "role=200")
	noam := s.signIn("noam@example.com")
	ada.invite(200, "kim@example.com", "group_ids=["+group+"]")
	id := s.invitation("kim@example.com")
	noam.want(409, "POST", "/whisperwell/1/invitation/"+id+"/link", "")
	equal(t, "sending again", noam.zulip(400, "POST", invites+"/"+id+"/resend", "").at("msg"), "Insufficient permission")
	first := ada.copyLink(id)
	second := ada.copyLink(id)
	s.anonymous().want(400, "POST", lookPath, holding(first))
	s.anonymous().want(204, "POST", joinPath, joining(second, "Kim"))
}

func TestSendInvitationAgain(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	smtp, _ := withMail(s)
	ada := s.signIn("ada@example.com")
	ada.invite(200, "kim@example.com")
	first := sentTo(t, smtp, 0, "kim@example.com")
	again := invites + "/" + s.invitation("kim@example.com") + "/resend"
	ada.zulip(400, "POST", again, "")
	ada.invite(400, "KIM@example.com")
	s.anonymous().want(200, "POST", lookPath, holding(first))
	s.exec("UPDATE invitation_emails SET sent_at = sent_at - interval '6 minutes'")
	ada.zulip(200, "POST", again, "")
	second := sentTo(t, smtp, 1, "kim@example.com")
	s.anonymous().want(400, "POST", lookPath, holding(first))
	s.anonymous().want(204, "POST", joinPath, joining(second, "Kim"))
	ada.zulip(400, "POST", again, "")
}

func TestLimitOfInvitations(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	withMail(s)
	mei := s.signIn("mei@example.com")
	s.exec("INSERT INTO invitation_emails (user_id, email, sent_at) SELECT $1, n || '@example.org', now() - interval '1 hour' FROM generate_series(1, 98) n", s.mei)
	equal(t, "limit", mei.invite(400, "a@example.com,b@example.com,c@example.com").at("daily_limit_reached"), true)
	equal(t, "nobody", s.count("SELECT count(*) FROM invitations"), 0)
	// Two at once can't both use what is left.
	body := func(n int) string {
		return form("invitee_emails", fmt.Sprintf("d%d@example.com,e%d@example.com", n, n)) + "&stream_ids=[]"
	}
	results := make(chan int, 2)
	for n := range 2 {
		go func() {
			status, err := mei.send("POST", "/json"+invites, body(n))
			if err != nil {
				t.Error(err)
			}
			results <- status
		}()
	}
	equal(t, "one of them", <-results+<-results, 600)
	equal(t, "invited", s.count("SELECT count(*) FROM invitations"), 2)
	s.exec("UPDATE invitation_emails SET sent_at = sent_at - interval '25 hours'")
	mei.invite(200, "f@example.com")
}

func TestInvitationIsUsedOnce(t *testing.T) {
	t.Parallel()
	s, ada, _, _, _ := newPeopleSite(t)
	ada.invite(200, "kim@example.com")
	ada.invite(200, "kim@example.com", "invite_as=300")
	token := ada.copyLink(s.invitation("kim@example.com"))
	results := make(chan int, 2)
	for range 2 {
		go func() {
			status, err := s.anonymous().send("POST", joinPath, joining(token, "Kim"))
			if err != nil {
				t.Error(err)
			}
			results <- status
		}()
	}
	equal(t, "one of them", <-results+<-results, 604)
	equal(t, "the other one ended", ada.invited(), "")

	// An account that is made in another way ends them too, and so does a new address.
	ada.invite(200, "rosa@example.com, lee@example.com")
	s.addUser("rosa@example.com", "Rosa Lima", auth.Member)
	s.exec("UPDATE users SET email = 'LEE@example.com' WHERE user_id = $1", s.mei)
	equal(t, "ended", ada.invited(), "")
}

func TestLinkForSeveral(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	const make = invites + "/multiuse"
	ada.zulip(400, "POST", make, "") // without email nobody can confirm an address
	smtp, _ := withMail(s)
	ada = s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	equal(t, "message", mei.zulip(400, "POST", make, "").at("msg"), "Insufficient permission")
	for _, role := range []string{"100", "200"} {
		ada.zulip(400, "POST", make, "invite_as="+role)
	}
	group := s.newGroup(ada, "Crew")
	link := ada.zulip(200, "POST", make, "invite_as=600&group_ids=["+group+"]").at("invite_link").(string)
	token := joinToken.FindStringSubmatch(link)[1]
	listed := ada.zulip(200, "GET", invites, "")
	equal(t, "listed", listed.at("invites", 0, "link_url"), link)
	id := number(listed.at("invites", 0, "id"))
	equal(t, "copying changes nothing", ada.copyLink(id), token)

	stranger := s.anonymous()
	about := stranger.want(200, "POST", lookPath, holding(token))
	equal(t, "no address yet", about.at("email"), "")
	stranger.want(400, "POST", joinPath, joining(token, "Kim")) // not confirmed
	address := func(status int, token, email string) {
		t.Helper()
		stranger.want(status, "POST", joinPath+"/address", fmt.Sprintf(`{"token":%q,"email":%q,"language":"fr"}`, token, email))
	}
	address(400, token, "kim")
	address(400, "WRONG", "kim@example.com")
	address(204, token, "kim@example.com")
	confirmed := sentTo(t, smtp, 0, "kim@example.com")
	address(204, token, "KIM@example.com") // too soon for another
	// Someone with an account learns it from their email, and nobody else does.
	address(204, token, "mei@example.com")
	for range 200 {
		if len(smtp.Messages()) > 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if data := text(t, smtp, 1); joinToken.MatchString(data) || !strings.Contains(data, "/sign-in") {
		t.Errorf("Mei got %s", data)
	}
	equal(t, "their address", stranger.want(200, "POST", lookPath, holding(confirmed)).at("email"), "kim@example.com")
	address(400, confirmed, "other@example.com")
	stranger.want(204, "POST", joinPath, joining(confirmed, "Kim"))
	kim := number(stranger.want(200, "GET", "/whisperwell/1/me", "").at("userId"))
	equal(t, "role", s.one("SELECT role::text FROM users WHERE user_id = $1", kim), "600")
	equal(t, "groups", s.groupsOf(kim), "Crew")
	// Its secret has ended, also after the address is free again.
	s.anonymous().want(400, "POST", joinPath, joining(confirmed, "Kim"))
	s.exec("UPDATE users SET email = 'kim@example.net' WHERE user_id = $1", kim)
	s.anonymous().want(400, "POST", joinPath, joining(confirmed, "Kim"))

	// Another administrator, who can't add people to the group, sees no link.
	s.addUser("ines@example.com", "Ines Prado", auth.Administrator)
	seen := s.signIn("ines@example.com").zulip(200, "GET", invites, "").at("invites", 0).(map[string]any)
	equal(t, "seen", seen["is_multiuse"], true)
	if link, ok := seen["link_url"]; ok {
		t.Errorf("Ines sees %v", link)
	}

	// It works again for others, until it is revoked. Then unfinished ones end too.
	address(204, token, "rosa@example.com")
	rosa := sentTo(t, smtp, 2, "rosa@example.com")
	ada.zulip(400, "DELETE", invites+"/"+id, "")
	ada.zulip(200, "DELETE", make+"/"+id, "")
	equal(t, "message", ada.zulip(400, "DELETE", make+"/"+id, "").at("msg"), "Invitation has already been revoked")
	s.anonymous().want(400, "POST", joinPath, joining(rosa, "Rosa"))
	s.anonymous().want(400, "POST", lookPath, holding(token))
}

// Two links send one email to an address, also at the same time. Turning email off
// ends what is confirmed already.
func TestConfirmingAnAddress(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	without := s.url
	smtp, _ := withMail(s)
	ada := s.signIn("ada@example.com")
	link := func() string {
		return joinToken.FindStringSubmatch(ada.zulip(200, "POST", invites+"/multiuse", "").at("invite_link").(string))[1]
	}
	one, two := link(), link()
	address := func(token, email string) {
		t.Helper()
		s.anonymous().want(204, "POST", joinPath+"/address", fmt.Sprintf(`{"token":%q,"email":%q}`, token, email))
	}

	// The first request for Kim is as far as saving the secret.
	ctx := t.Context()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(712407, hashtext('kim@example.com'))"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO invitation_addresses (hash, invitation_id, email) SELECT 'x', min(invitation_id), 'kim@example.com' FROM invitations"); err != nil {
		t.Fatal(err)
	}
	address(two, "Kim@example.com")
	address(two, "rosa@example.com")
	confirmed := sentTo(t, smtp, 0, "rosa@example.com")
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	address(one, "uma@example.com")
	sentTo(t, smtp, 1, "uma@example.com")
	equal(t, "secrets", s.count("SELECT count(*) FROM invitation_addresses WHERE email = 'kim@example.com'"), 1)

	s.url = without
	s.anonymous().want(409, "POST", lookPath, holding(confirmed))
	s.anonymous().want(409, "POST", joinPath, joining(confirmed, "Rosa"))
}

func TestInvitationsWithoutPasswords(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	withMail(s)
	ada := s.signIn("ada@example.com")
	link := ada.zulip(200, "POST", invites+"/multiuse", "").at("invite_link").(string)
	ada.invite(200, "kim@example.com")
	token := ada.copyLink(s.invitation("kim@example.com"))
	several := joinToken.FindStringSubmatch(link)[1]
	s.exec("UPDATE sign_in_settings SET passwords = false")
	// The server refuses, and not only the page: GHSA-xgvh-hg6v-gwjm.
	s.anonymous().want(403, "POST", lookPath, holding(several))
	s.anonymous().want(403, "POST", joinPath+"/address", `{"token":"`+several+`","email":"rosa@example.com"}`)
	equal(t, "passwords", s.anonymous().want(200, "POST", lookPath, holding(token)).at("passwords"), false)
	s.anonymous().want(403, "POST", joinPath, joining(token, "Kim"))
	ada.zulip(400, "POST", invites+"/multiuse", "")
}

// join begins to accept an invitation through p.
func (p *fakeIssuer) join(t *testing.T, c *client, token, claims string) string {
	t.Helper()
	id := p.id
	if id == "" {
		id = "main"
	}
	at := c.want(200, "POST", joinPath+"/provider", fmt.Sprintf(`{"token":%q,"provider":%q}`, token, id)).at("url").(string)
	return p.answer(t, c, at, "claims="+claims)
}

func TestInvitationThroughProvider(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	main, partners := twoProviders(t, s)
	ada := s.signIn("ada@example.com")
	group := s.newGroup(ada, "Crew")
	ada.invite(200, "Kim <kim@example.com>", "invite_as=300", "group_ids=["+group+"]")
	const kim = `{"sub":"kim","email":"KIM@example.com"}`
	main.signIn(t, s, `{"sub":"kim","email":"kim@example.com","email_verified":false}`, refused+"unverified")
	partners.signIn(t, s, kim, noAccount) // it isn't trusted with the domain
	c := main.signIn(t, s, kim, oidcDest)
	me := c.want(200, "GET", "/whisperwell/1/me", "")
	equal(t, "name", me.at("displayName"), "Kim")
	equal(t, "groups", s.groupsOf(number(me.at("userId"))), "Crew")
	equal(t, "role", s.one("SELECT role::text FROM users WHERE user_id = $1", number(me.at("userId"))), "300")
	equal(t, "used", ada.invited(), "")

	// One that isn't trusted with the address can't, even with the link.
	ada.invite(200, "rosa@example.com")
	token := ada.copyLink(s.invitation("rosa@example.com"))
	const rosa = `{"sub":"rosa","email":"rosa@example.com"}`
	stranger := s.anonymous()
	finishOIDC(t, stranger, partners.join(t, stranger, token, rosa), noAccount)
	stranger.want(400, "POST", joinPath+"/provider", `{"token":"WRONG","provider":"main"}`)
	stranger.want(404, "POST", joinPath+"/provider", fmt.Sprintf(`{"token":%q,"provider":"none"}`, token))

	// A link that ended while someone was away gives no other invitation instead.
	ada.invite(200, "uma@example.com", "invite_as=600")
	ada.invite(200, "uma@example.com")
	first := s.one("SELECT min(invitation_id)::text FROM invitations WHERE email = 'uma@example.com'")
	at := main.join(t, stranger, ada.copyLink(first), `{"sub":"uma","email":"uma@example.com"}`)
	ada.zulip(200, "DELETE", invites+"/"+first, "")
	finishOIDC(t, stranger, at, refused+"use-link")

	// The link is for one address. The person's own account there stays unused.
	finishOIDC(t, stranger, main.join(t, stranger, token, `{"sub":"x","email":"x@example.com"}`), refused+"other-address")
	equal(t, "nobody", s.count("SELECT count(*) FROM users WHERE email = 'x@example.com'"), 0)
	res := redirect(t, stranger, main.join(t, stranger, token, rosa))
	equal(t, "home", res.Header.Get("Location"), "/")
	stranger.want(200, "GET", "/whisperwell/1/me", "")
}

// Without its link, the invitation of an administrator stays open, and no
// ordinary account takes its place.
func TestAdministratorsNeedTheLink(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	main, partners := twoProviders(t, s)
	ada := s.signIn("ada@example.com")
	ada.want(204, "PUT", settingsPath, `{"passwords":true,"accountDomains":[{"domain":"example.org","provider":"partners"},{"domain":"example.com","provider":"main"}]}`)
	for _, tt := range []struct {
		p     *fakeIssuer
		email string
		role  string
	}{{main, "root@example.com", "200"}, {partners, "boss@example.org", "100"}} {
		ada.invite(200, tt.email, "invite_as="+tt.role)
		ada.invite(200, tt.email)
		claims := fmt.Sprintf(`{"sub":%q,"email":%q}`, tt.email, tt.email)
		tt.p.signIn(t, s, claims, refused+"use-link")
		equal(t, "nobody", s.count("SELECT count(*) FROM users WHERE email = '"+tt.email+"'"), 0)
		token := ada.copyLink(s.one("SELECT invitation_id::text FROM invitations WHERE email = $1 AND role < 300", tt.email))
		c := s.anonymous()
		at := tt.p.join(t, c, token, claims)
		equal(t, "home", redirect(t, c, at).Header.Get("Location"), "/")
		equal(t, "role", s.one("SELECT role::text FROM users WHERE email = $1", tt.email), tt.role)
	}
	// A link that was replaced after the person left for the provider is no link.
	ada.invite(200, "late@example.com", "invite_as=200")
	id := s.invitation("late@example.com")
	c := s.anonymous()
	at := main.join(t, c, ada.copyLink(id), `{"sub":"late","email":"late@example.com"}`)
	ada.copyLink(id)
	finishOIDC(t, c, at, refused+"use-link")
}

// A provider shows which address is someone's, so a link for several people works
// without passwords and without email.
func TestLinkForSeveralThroughProvider(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	main, partners := twoProviders(t, s)
	ada := s.signIn("ada@example.com")
	group := s.newGroup(ada, "Crew")
	s.exec("UPDATE sign_in_settings SET passwords = false")
	link := ada.zulip(200, "POST", invites+"/multiuse", "invite_as=600&group_ids=["+group+"]").at("invite_link").(string)
	token := joinToken.FindStringSubmatch(link)[1]
	c := s.anonymous()
	about := c.want(200, "POST", lookPath, holding(token))
	equal(t, "address", about.at("email"), "")
	equal(t, "passwords", about.at("passwords"), false)
	c.want(409, "POST", joinPath+"/address", `{"token":"`+token+`","email":"kim@example.com"}`)
	c.want(403, "POST", joinPath, joining(token, "Kim"))

	joined := func(sub, email string) string {
		t.Helper()
		c := s.anonymous()
		at := main.join(t, c, token, fmt.Sprintf(`{"sub":%q,"email":%q,"name":"Kim Novak"}`, sub, email))
		equal(t, "home", redirect(t, c, at).Header.Get("Location"), "/")
		return number(c.want(200, "GET", "/whisperwell/1/me", "").at("userId"))
	}
	for _, who := range []string{"kim", "rosa"} {
		id := joined(who, strings.ToUpper(who[:1])+who[1:]+"@Example.com") // providers keep capitals
		equal(t, "role", s.one("SELECT role::text FROM users WHERE user_id = $1", id), "600")
		equal(t, "groups", s.groupsOf(id), "Crew")
		equal(t, "address", s.one("SELECT email::text FROM users WHERE user_id = $1", id), who+"@example.com")
	}
	// Someone with an account signs in to it, and gets nothing from the link.
	mei := joined("mei", "mei@example.com")
	equal(t, "Mei", mei, s.mei)
	equal(t, "Mei's groups", s.groupsOf(mei), "")

	// An address counts only if the provider checked it, and may speak for it.
	finishOIDC(t, c, main.join(t, c, token, `{"sub":"x","email":"x@example.com","email_verified":false}`), refused+"unverified")
	finishOIDC(t, c, partners.join(t, c, token, `{"sub":"x","email":"x@example.com"}`), noAccount)
	// Nobody gets in with a link that ended while they were away.
	at := main.join(t, c, token, `{"sub":"x","email":"x@example.com"}`)
	id := s.one("SELECT invitation_id::text FROM invitations WHERE several")
	ada.zulip(200, "DELETE", invites+"/multiuse/"+id, "")
	finishOIDC(t, c, at, refused+"use-link")
	equal(t, "nobody", s.count("SELECT count(*) FROM users WHERE email = 'x@example.com'"), 0)
}

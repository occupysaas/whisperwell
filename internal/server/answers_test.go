package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/backend"
	"github.com/emersion/go-imap/backend/memory"
	imapclient "github.com/emersion/go-imap/client"
	imapserver "github.com/emersion/go-imap/server"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/mail/mailtest"
	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/notifications"
	"github.com/occupysaas/whisperwell/internal/people"
)

// answering is a site whose emails can be answered.
type answering struct {
	*missing
	addr    string
	service *notifications.Service
	broken  *broken
}

// broken is a mailbox server that can't show one email.
type broken struct {
	backend.Backend
	uid atomic.Uint32
}

type brokenUser struct {
	backend.User
	of *broken
}

type brokenBox struct {
	backend.Mailbox
	of *broken
}

func (b *broken) Login(c *imap.ConnInfo, name, password string) (backend.User, error) {
	u, err := b.Backend.Login(c, name, password)
	return brokenUser{u, b}, err
}

func (u brokenUser) GetMailbox(name string) (backend.Mailbox, error) {
	m, err := u.User.GetMailbox(name)
	return brokenBox{m, u.of}, err
}

func (m brokenBox) ListMessages(uid bool, set *imap.SeqSet, items []imap.FetchItem, ch chan<- *imap.Message) error {
	if bad := m.of.uid.Load(); bad != 0 && uid && set.Contains(bad) {
		close(ch)
		return errors.New("this email is damaged")
	}
	return m.Mailbox.ListMessages(uid, set, items, ch)
}

func newAnswering(t *testing.T) *answering {
	m := newMissing(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mailboxes := &broken{Backend: memory.New()}
	srv := imapserver.New(mailboxes)
	srv.AllowInsecureAuth = true
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	box, err := notifications.ReadMailbox(notifications.Mailbox{Address: "whisperwell@example.com", Addr: ln.Addr().String(), Username: "username", Password: "password", TLS: "off"})
	if err != nil {
		t.Fatal(err)
	}
	accounts := &auth.Service{DB: m.db, Origin: func(*http.Request) string { return mailSite }}
	return &answering{missing: m, addr: ln.Addr().String(), broken: mailboxes, service: &notifications.Service{DB: m.db, Mail: m.sender, Site: mailSite, Mailbox: box,
		Messages: &messages.Service{DB: m.db, People: &people.Service{DB: m.db, Auth: accounts}}}}
}

// email is what Mei gets about what happened, and the address for her answer.
func (a *answering) email() (text, to string) {
	a.t.Helper()
	for range 2 {
		if err := a.service.Once(a.t.Context()); err != nil {
			a.t.Fatal(err)
		}
		a.exec("UPDATE missed_messages SET due = now()")
	}
	if err := a.service.Once(a.t.Context()); err != nil {
		a.t.Fatal(err)
	}
	// Ada gets some too, about Mei's answers.
	var newest string
	for _, m := range a.smtp.Messages() {
		if m.To == "mei@example.com" {
			newest = m.Data
		}
	}
	header, text, page := mailtest.Read(a.t, newest)
	to = strings.Trim(header.Get("Reply-To"), "<>")
	if !regexp.MustCompile(`^whisperwell\+[a-z2-7]{26}@example\.com$`).MatchString(to) {
		a.t.Fatal(to)
	}
	if !strings.HasPrefix(text, "=== Write your answer above this line ===\n") || !strings.Contains(page, "=== Write your answer above this line ===") {
		a.t.Fatal(text, page)
	}
	return text, to
}

func (a *answering) mailbox(do func(c *imapclient.Client)) {
	a.t.Helper()
	c, err := imapclient.Dial(a.addr)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = c.Logout() }()
	if err := c.Login("username", "password"); err != nil {
		a.t.Fatal(err)
	}
	do(c)
}

// arrive puts an email in the mailbox and lets the server read it.
func (a *answering) arrive(from, to, more, body string) {
	a.t.Helper()
	raw := fmt.Sprintf("From: %s\r\nTo: <%s>\r\nMessage-ID: <%d@example.com>\r\n%s\r\n%s", from, to, time.Now().UnixNano(), more, strings.ReplaceAll(body, "\n", "\r\n"))
	a.put(raw)
	a.read()
}

func (a *answering) put(raw string) {
	a.t.Helper()
	a.mailbox(func(c *imapclient.Client) {
		if err := c.Append("INBOX", nil, time.Now(), strings.NewReader(raw)); err != nil {
			a.t.Fatal(err)
		}
	})
}

// flags are those of each email after the one that is there from the start.
func (a *answering) flags() (all []string) {
	a.t.Helper()
	a.mailbox(func(c *imapclient.Client) {
		if _, err := c.Select("INBOX", true); err != nil {
			a.t.Fatal(err)
		}
		set := new(imap.SeqSet)
		set.AddRange(1, 0)
		got := make(chan *imap.Message, 50)
		if err := c.Fetch(set, []imap.FetchItem{imap.FetchFlags}, got); err != nil {
			a.t.Fatal(err)
		}
		for m := range got {
			if m.SeqNum > 1 {
				all = append(all, strings.Join(slices.DeleteFunc(m.Flags, func(f string) bool { return f == imap.RecentFlag }), " "))
			}
		}
	})
	return all
}

// again takes the marks away, as if the server had stopped before it made them.
func (a *answering) again() {
	a.t.Helper()
	a.mailbox(func(c *imapclient.Client) {
		if _, err := c.Select("INBOX", false); err != nil {
			a.t.Fatal(err)
		}
		all := new(imap.SeqSet)
		all.AddRange(1, 0)
		if err := c.Store(all, imap.FormatFlagsOp(imap.RemoveFlags, true), []any{imap.SeenFlag, imap.DeletedFlag}, nil); err != nil {
			a.t.Fatal(err)
		}
	})
	a.read()
}

func (a *answering) read() {
	a.t.Helper()
	if err := a.service.ReadMailboxOnce(a.t.Context()); err != nil {
		a.t.Fatal(err)
	}
}

// last is the newest message: who wrote it, where, with what and what.
func (a *answering) last() string {
	return a.one(`SELECT concat_ws('|', u.display_name, coalesce(c.name || '>' || m.topic, 'direct'), m.client, m.content)
		FROM messages m JOIN users u ON u.user_id = m.sender_id LEFT JOIN channels c USING (channel_id) ORDER BY m.message_id DESC LIMIT 1`)
}

const fromMei = "Mei <Mei@example.com>"

func TestAnswerByEmail(t *testing.T) {
	t.Parallel()
	a := newAnswering(t)
	a.write("Lunch?")
	text, to := a.email()
	quoted := "> " + strings.ReplaceAll(text, "\n", "\n> ")
	a.arrive(fromMei, to, "", "Yes, **noon**.\n\nOn 1 Jan 2027, at 10:00, Whisperwell <whisperwell@example.com> wrote:\n"+quoted)
	equal(t, "direct", a.last(), "Mei Tanaka|direct|Email|Yes, **noon**.")
	a.arrive(fromMei, to, "", "Once more\n")
	equal(t, "again", a.last(), "Mei Tanaka|direct|Email|Once more")

	// The conversation moves before the answer.
	id := a.say("Plan", "@**Mei Tanaka**")
	_, to = a.email()
	a.ada.zulip(200, "PATCH", "/messages/"+id, form("topic", "Later", "send_notification_to_new_thread", "false"))
	a.arrive(fromMei, strings.ToUpper(to), "", "Fine\n")
	equal(t, "moved", a.last(), "Mei Tanaka|Lobby>Later|Email|Fine")
	a.mailbox(func(c *imapclient.Client) {
		if _, err := c.Select("INBOX", true); err != nil {
			t.Fatal(err)
		}
		all := imap.NewSearchCriteria()
		all.WithoutFlags = []string{imap.DeletedFlag}
		left, err := c.Search(all)
		equal(t, "only the email from before stays", fmt.Sprint(len(left), err), "1 <nil>")
	})
}

func TestAnswerByEmailRefused(t *testing.T) {
	t.Parallel()
	a := newAnswering(t)
	a.say("Plan", "@**Mei Tanaka**")
	_, to := a.email()
	count := func() string { return a.one("SELECT count(*)::text FROM messages") }
	before := count()
	a.arrive(fromMei, to, "Auto-Submitted: auto-replied\r\n", "I am away\n")
	a.arrive(fromMei, strings.Replace(to, "+", "+a", 1), "", "Hi\n")
	a.arrive(fromMei, "whisperwell+"+strings.Repeat("a", 26)+"@example.com", "", "Hi\n")
	equal(t, "nothing", count(), before)

	bot := a.one("SELECT display_name FROM users WHERE server_bot = 'notices'")
	failed := bot + "|direct|Internal|Your answer by email was not sent. Open the conversation and write it there."
	a.arrive("Someone <someone@example.com>", to, "", "Hi\n")
	equal(t, "another sender", a.last(), bot+"|direct|Internal|An answer by email was not sent, because it did not come from the email address of your account.")
	a.arrive(fromMei, to, "", "\n")
	equal(t, "empty", a.last(), failed)
	a.mei.zulip(200, "DELETE", "/users/me/subscriptions", form("subscriptions", `["Lobby"]`))
	a.exec("UPDATE channels SET private = true, shared_history = false WHERE name = 'Lobby'")
	a.write("Something else")
	a.arrive(fromMei, to, "", "Hi\n")
	equal(t, "no longer in the channel", a.last(), failed)
	before = count()
	a.exec("UPDATE users SET active = false WHERE email = 'mei@example.com'")
	a.arrive(fromMei, to, "", "Hi\n")
	equal(t, "account off", count(), before)
}

func TestAnswerByEmailOnce(t *testing.T) {
	t.Parallel()
	a := newAnswering(t)
	a.write("Lunch?")
	_, to := a.email()
	a.arrive(fromMei, to, "Content-Type: multipart/mixed; boundary=x\r\n", "--x\nContent-Type: text/plain\n\nSee this\n--x\nContent-Disposition: attachment; filename=a.txt\n\nabc\n--x--\n")
	count := func(text string) string { return a.one("SELECT count(*)::text FROM messages WHERE content = $1", text) }
	note := "Your answer by email was sent, but without its files. Open the conversation to add them."
	equal(t, "sent", count("See this")+count(note), "11")
	// The server stopped before it marked the email.
	a.again()
	equal(t, "not again", count("See this")+count(note), "11")
}

func TestMailboxSettings(t *testing.T) {
	t.Parallel()
	good := notifications.Mailbox{Address: "*@answers.example.com", Addr: "imap.example.com:993", Username: "u", Password: "p"}
	if box, err := notifications.ReadMailbox(good); err != nil || box == nil {
		t.Error(err)
	}
	if box, err := notifications.ReadMailbox(notifications.Mailbox{}); err != nil || box != nil {
		t.Error(box, err)
	}
	for _, change := range []func(*notifications.Mailbox){
		func(m *notifications.Mailbox) { m.Address = "nobody" }, func(m *notifications.Mailbox) { m.Address = "a@*.example.com" },
		func(m *notifications.Mailbox) { m.Address = "Name <a@example.com>" }, func(m *notifications.Mailbox) { m.Address = "*+*@example.com" },
		func(m *notifications.Mailbox) { m.Addr = "imap.example.com" }, func(m *notifications.Mailbox) { m.Password = "" }, func(m *notifications.Mailbox) { m.TLS = "on" },
	} {
		bad := good
		change(&bad)
		if _, err := notifications.ReadMailbox(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestAnswerByEmailAddressed(t *testing.T) {
	t.Parallel()
	a := newAnswering(t)
	a.write("Lunch?")
	_, to := a.email()
	count := func(text string) string { return a.one("SELECT count(*)::text FROM messages WHERE content = $1", text) }
	for i, header := range []string{"Cc", "Delivered-To"} {
		text := fmt.Sprint("By header ", i)
		a.put(fmt.Sprintf("From: %s\r\nTo: Ada <ada@example.com>\r\n%s: <%s>\r\n\r\n%s\r\n", fromMei, header, to, text))
		a.read()
		equal(t, header, count(text), "1")
	}
	// Two short answers without a Message-ID are two answers.
	for range 2 {
		a.put(fmt.Sprintf("From: %s\r\nTo: <%s>\r\n\r\nYes\r\n", fromMei, to))
	}
	a.read()
	equal(t, "both", count("Yes"), "2")
	a.again()
	equal(t, "and no more", count("Yes"), "2")

	// Someone else's email in the same mailbox isn't touched.
	a.put("From: news@example.com\r\nTo: <whisperwell+news@example.com>\r\n\r\nNews\r\n")
	a.read()
	all := a.flags()
	equal(t, "news", all[len(all)-1], "")

	// A program quotes the secret address without a mark of ours after it.
	a.arrive(fromMei, to, "", "Fine\nReply-To: "+to+"\n")
	equal(t, "no address", a.last(), "Mei Tanaka|direct|Email|Fine")

	a.exec("UPDATE reply_addresses SET made = now() - interval '61 days'")
	a.arrive(fromMei, to, "", "Too late\n")
	equal(t, "expired", count("Too late"), "0")
}

func TestAnswerByEmailRefusedOnce(t *testing.T) {
	t.Parallel()
	a := newAnswering(t)
	a.say("Plan", "@**Mei Tanaka**")
	_, to := a.email()
	a.exec("UPDATE channels SET archived = true WHERE name = 'Lobby'")
	count := func() string { return a.one("SELECT count(*)::text FROM messages") }
	before := count()
	a.arrive(fromMei, to, "Content-Type: multipart/mixed; boundary=x\r\n", "--x\nContent-Type: text/plain\n\nSee this\n--x\nContent-Disposition: attachment; filename=a.txt\n\nabc\n--x--\n")
	after := count()
	if before == after {
		t.Error("nobody was told")
	}
	a.again()
	equal(t, "told once", count(), after)
	equal(t, "the email stays", fmt.Sprint(a.flags()), `[\Seen]`)
}

// TestAnswerByEmailDamaged has an email that the mailbox can't show.
func TestAnswerByEmailDamaged(t *testing.T) {
	t.Parallel()
	a := newAnswering(t)
	a.write("Lunch?")
	_, to := a.email()
	put := func(text string) { a.put(fmt.Sprintf("From: %s\r\nTo: <%s>\r\n\r\n%s\r\n", fromMei, to, text)) }
	put("First")
	put("Second")
	a.mailbox(func(c *imapclient.Client) {
		if _, err := c.Select("INBOX", true); err != nil {
			t.Fatal(err)
		}
		search := imap.NewSearchCriteria()
		search.Text = []string{"First"}
		found, err := c.UidSearch(search)
		if err != nil || len(found) != 1 {
			t.Fatal(found, err)
		}
		a.broken.uid.Store(found[0])
	})
	a.read()
	equal(t, "the other", a.last(), "Mei Tanaka|direct|Email|Second")
	a.broken.uid.Store(0)
	a.read()
	equal(t, "later", a.last(), "Mei Tanaka|direct|Email|First")
}

// TestAnswerByEmailMoving moves the conversation after the server looked where it is.
func TestAnswerByEmailMoving(t *testing.T) {
	t.Parallel()
	a := newAnswering(t)
	id := a.say("Plan", "@**Mei Tanaka**")
	_, to := a.email()
	a.exec(fmt.Sprintf(`CREATE FUNCTION move_now() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		UPDATE messages SET topic = 'Secret' WHERE message_id = %s; RETURN NULL; END $$`, id))
	a.exec("CREATE TRIGGER move_now AFTER INSERT ON messages FOR EACH ROW EXECUTE FUNCTION move_now()")
	a.arrive(fromMei, to, "", "Fine\n")
	equal(t, "not in the old one", a.one("SELECT count(*)::text FROM messages WHERE content = 'Fine'"), "0")
	a.exec("DROP TRIGGER move_now ON messages")
	a.exec("UPDATE messages SET topic = 'Secret' WHERE message_id = $1", id)
	a.read()
	equal(t, "in the new one", a.last(), "Mei Tanaka|Lobby>Secret|Email|Fine")
}

// TestAnswerByEmailOneConnection reads the mailbox while the database has one connection.
func TestAnswerByEmailOneConnection(t *testing.T) {
	t.Parallel()
	a := newAnswering(t)
	a.write("Lunch?")
	_, to := a.email()
	config := a.db.Config()
	config.MaxConns, config.MinConns = 1, 0
	small, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer small.Close()
	a.service.DB = small
	a.service.Messages.DB = small
	a.service.Messages.People.DB = small
	a.service.Messages.People.Auth.DB = small
	a.put(fmt.Sprintf("From: %s\r\nTo: <%s>\r\n\r\nYes\r\n", fromMei, to))
	short, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := a.service.ReadMailboxOnce(short); err != nil {
		t.Fatal(err)
	}
	equal(t, "sent", a.last(), "Mei Tanaka|direct|Email|Yes")
}

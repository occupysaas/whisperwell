package mail

import (
	"errors"
	"mime"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/mail/mailtest"
)

func sender(t *testing.T, addr string) *Sender {
	t.Helper()
	s, err := New(Config{Addr: addr, From: "Whisperwell <whisperwell@example.com>", TLS: "off"}, "https://whisperwell.example.com")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSend(t *testing.T) {
	t.Parallel()
	server := mailtest.New(t)
	summary := strings.Repeat("Größe ", 40) + "<b>\r\nBcc: eve@example.com"
	err := sender(t, server.Addr).Send(t.Context(), Message{
		To: "mei@example.com", Language: "fr", Subject: "[Design] " + summary, Title: "Design " + summary,
		Text: Phrase{Key: "email.invitation", Values: map[string]string{"actor": "Ada <i>\nBello"}},
		Link: "https://whisperwell.example.com/channels/7", Button: Phrase{Key: "signIn.submit"},
		Stop: "https://whisperwell.example.com/email/stop/abc", ID: "one", Thread: "issue-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := server.Messages()
	if len(got) != 1 || got[0].From != "whisperwell@example.com" || got[0].To != "mei@example.com" {
		t.Fatalf("the server got %+v", got)
	}
	for line := range strings.SplitSeq(got[0].Data, "\r\n") {
		if len(line) > 100 && !strings.HasPrefix(line, "List-Unsubscribe") && !strings.HasPrefix(line, "Content-Type") {
			t.Errorf("a line has %d characters", len(line))
		}
	}
	header, text, page := mailtest.Read(t, got[0].Data)
	subject, err := new(mime.WordDecoder).DecodeHeader(header.Get("Subject"))
	if err != nil || !strings.HasPrefix(subject, "[Design] Größe") || !strings.HasSuffix(subject, "<b>  Bcc: eve@example.com") {
		t.Errorf("subject = %q, %v", subject, err)
	}
	for name, want := range map[string]string{
		"Bcc": "", "Message-Id": "<one@whisperwell.example.com>", "References": "<issue-1@whisperwell.example.com>",
		"List-Unsubscribe": "<https://whisperwell.example.com/email/stop/abc>", "List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
	} {
		if header.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, header.Get(name), want)
		}
	}
	if !strings.Contains(text, "Ada <i> Bello") || !strings.Contains(text, "/channels/7") || !strings.Contains(text, "/email/stop/abc") {
		t.Errorf("text = %q", text)
	}
	if !strings.Contains(page, `lang="fr" dir="ltr"`) || !strings.Contains(page, "<bdi>Ada &lt;i&gt; Bello</bdi>") || strings.Contains(page, "<b>") {
		t.Errorf("page = %q", page)
	}
}

func TestHebrewAndUnknownLanguages(t *testing.T) {
	t.Parallel()
	server := mailtest.New(t)
	s := sender(t, server.Addr)
	for _, language := range []string{"he", "xx"} {
		if err := s.Send(t.Context(), Message{To: "a@example.com", Language: language,
			Text: Phrase{Key: "email.link", Values: map[string]string{"actor": "Ada"}}}); err != nil {
			t.Fatal(err)
		}
	}
	_, text, page := mailtest.Read(t, server.Messages()[0].Data)
	if !strings.Contains(text, "\u2068Ada\u2069") || !strings.Contains(page, `lang="he" dir="rtl"`) {
		t.Errorf("Hebrew gave %q and %q", text, page)
	}
	_, text, page = mailtest.Read(t, server.Messages()[1].Data)
	if !strings.HasPrefix(text, "Ada sent you a link") || !strings.Contains(page, `lang="en" dir="ltr"`) {
		t.Errorf("an unknown language gave %q and %q", text, page)
	}
}

func TestFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(*mailtest.Server)
		want  error // nil for one that may be tried again
	}{
		{"unknown address", func(s *mailtest.Server) { s.Answer("RCPT", "550 no such person") }, ErrRefused},
		{"busy", func(s *mailtest.Server) { s.Answer("RCPT", "451 later") }, nil},
		{"message refused", func(s *mailtest.Server) { s.Answer(".", "554 spam") }, ErrRefused},
		{"message later", func(s *mailtest.Server) { s.Answer(".", "452 full") }, nil},
		{"hangs up after the message", func(s *mailtest.Server) { s.Answer(".", "") }, ErrUnsure},
		{"hangs up before the message", func(s *mailtest.Server) { s.Answer("DATA", "") }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := mailtest.New(t)
			tt.setup(server)
			err := sender(t, server.Addr).Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}})
			if err == nil || errors.Is(err, ErrRefused) != (tt.want == ErrRefused) || errors.Is(err, ErrUnsure) != (tt.want == ErrUnsure) {
				t.Errorf("Send = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestNeedsTLS(t *testing.T) {
	t.Parallel()
	server := mailtest.New(t)
	s, err := New(Config{Addr: server.Addr, From: "a@example.com", Username: "a", Password: "secret"}, "https://whisperwell.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(t.Context(), Message{To: "a@example.com", Text: Phrase{Key: "email.testText"}}); err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Errorf("Send = %v, want an error about TLS", err)
	}
	if len(server.Messages()) != 0 {
		t.Error("it was sent without TLS")
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	const site = "https://whisperwell.example.com"
	good := Config{Addr: "smtp.example.com:587", From: "a@example.com"}
	if s, err := New(Config{}, ""); s != nil || err != nil {
		t.Errorf("no settings gave %v, %v", s, err)
	}
	if _, err := New(good, site); err != nil {
		t.Error(err)
	}
	tests := []struct {
		name, site, want string
		change           func(*Config)
	}{
		{"no address", site, "WHISPERWELL_SMTP_ADDR", func(c *Config) { c.Addr = "" }},
		{"no port", site, "WHISPERWELL_SMTP_ADDR", func(c *Config) { c.Addr = "smtp.example.com" }},
		{"no sender", site, "WHISPERWELL_SMTP_FROM", func(c *Config) { c.From = "" }},
		{"no password", site, "WHISPERWELL_SMTP_PASSWORD", func(c *Config) { c.Username = "a" }},
		{"other TLS", site, "WHISPERWELL_SMTP_TLS", func(c *Config) { c.TLS = "no" }},
		{"no site", "", "WHISPERWELL_URL", func(*Config) {}},
	}
	for _, tt := range tests {
		c := good
		tt.change(&c)
		if _, err := New(c, tt.site); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: New = %v, want an error about %s", tt.name, err, tt.want)
		}
	}
}

// The web app doesn't use all of these, so nothing else would miss them.
func TestTexts(t *testing.T) {
	t.Parallel()
	for language := range catalogs() {
		for _, key := range []string{"email.stop", "email.why", "email.link", "email.linkNote", "email.testText", "email.invitation", "email.invitationNote", "email.confirm", "email.confirmNote", "email.hasAccount", "email.hasAccountNote", "join.title", "email.forgotten", "email.forgottenNote", "email.noPassword", "email.noPasswordNote", "password.set", "signIn.submit"} {
			if Translate(language, key) == "" {
				t.Errorf("%s has no %s", language, key)
			}
		}
	}
}

// The whole of an email, so that a change to it is on purpose.
func TestWholeMessage(t *testing.T) {
	t.Parallel()
	server := mailtest.New(t)
	if err := sender(t, server.Addr).Send(t.Context(), Message{
		To: "mei@example.com", Language: "en", Subject: "[Design] Broken", Title: "Design Broken",
		Text: Phrase{Key: "email.invitation", Values: map[string]string{"actor": "Ada"}},
		Link: "https://whisperwell.example.com/channels/7", Button: Phrase{Key: "signIn.submit"},
		Note: Phrase{Key: "email.why", Values: map[string]string{"site": "https://whisperwell.example.com"}},
		Stop: "https://whisperwell.example.com/email/stop/abc",
	}); err != nil {
		t.Fatal(err)
	}
	_, text, page := mailtest.Read(t, server.Messages()[0].Data)
	const wantText = "Ada invited you to Whisperwell\n\nDesign Broken\n\nSign in\nhttps://whisperwell.example.com/channels/7\n\n" +
		"You get this email because you have an account at https://whisperwell.example.com.\n\n" +
		"Stop these emails\nhttps://whisperwell.example.com/email/stop/abc\n"
	const wantPage = `<!DOCTYPE html>
<html lang="en" dir="ltr">
<head><meta charset="utf-8"><meta name="color-scheme" content="light dark"><title>[Design] Broken</title></head>
<body style="margin:24px;max-width:560px;font-family:sans-serif;font-size:16px;line-height:1.5">
<p><bdi>Ada</bdi> invited you to Whisperwell</p>
<p style="font-size:18px;font-weight:bold"><bdi>Design Broken</bdi></p>
<p><a href="https://whisperwell.example.com/channels/7" style="display:inline-block;padding:12px 20px;background:#a50e13;color:#ffffff;font-weight:bold;text-decoration:none">Sign in</a></p>
<p style="font-size:14px">You get this email because you have an account at <bdi>https://whisperwell.example.com</bdi>.</p>
<p style="font-size:14px"><a href="https://whisperwell.example.com/email/stop/abc">Stop these emails</a></p>
</body>
</html>
`
	if text != wantText {
		t.Errorf("text = %q, want %q", text, wantText)
	}
	if page != wantPage {
		t.Errorf("page = %q, want %q", page, wantPage)
	}
}

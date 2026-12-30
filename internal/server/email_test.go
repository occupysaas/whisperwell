package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/mail/mailtest"
)

const mailSite = "https://whisperwell.example.com"

// withMail answers on the same database, but can send emails.
func withMail(s *site) (*mailtest.Server, *mail.Sender) {
	s.t.Helper()
	smtp := mailtest.New(s.t)
	sender, err := mail.New(mail.Config{Addr: smtp.Addr, From: "whisperwell@example.com", TLS: "off"}, mailSite)
	if err != nil {
		s.t.Fatal(err)
	}
	handler, err := New(Config{App: fstest.MapFS{}, DB: s.db, Mail: sender})
	if err != nil {
		s.t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	s.t.Cleanup(srv.Close)
	s.url = srv.URL
	return smtp, sender
}

func TestPasswordLinkEmail(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const send, test = "/whisperwell/1/email/password-link", "/whisperwell/1/email/test"
	ada := s.signIn("ada@example.com")
	equal(t, "off", ada.want(200, "GET", "/whisperwell/1/email", "").at("server"), "")
	equal(t, "no email", ada.want(200, "GET", "/whisperwell/1/session", "").at("email"), false)
	ada.want(409, "POST", test, "")
	ada.want(409, "POST", send, `{"token":"x"}`)

	smtp, _ := withMail(s)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	equal(t, "server", ada.want(200, "GET", "/whisperwell/1/email", "").at("server"), smtp.Addr)
	equal(t, "email", ada.want(200, "GET", "/whisperwell/1/session", "").at("email"), true)
	ada.want(204, "PUT", "/whisperwell/1/language", `"fr"`)
	equal(t, "language", ada.want(200, "GET", "/whisperwell/1/session", "").at("language"), "fr")
	noam := s.addBare("noam@example.com", "Noam", auth.Member)
	token := ada.want(200, "POST", peoplePath+"/"+noam+"/link", "").at("token").(string)
	for _, path := range []string{send, test} {
		mei.want(403, "POST", path, `{"token":"`+token+`"}`)
		s.anonymous().want(401, "POST", path, `{"token":"`+token+`"}`)
	}
	mei.want(403, "GET", "/whisperwell/1/email", "")
	ada.want(404, "POST", send, `{"token":"wrong"}`)
	ada.want(204, "POST", send, `{"token":"`+token+`"}`)
	ada.want(204, "POST", test, "")
	got := smtp.Messages()
	equal(t, "messages", len(got), 2)
	equal(t, "to Noam", got[0].To, "noam@example.com")
	equal(t, "to Ada", got[1].To, "ada@example.com")
	if data := strings.ReplaceAll(got[0].Data, "=\r\n", ""); !strings.Contains(data, "/password#"+token) || !strings.Contains(data, `lang=3D"fr"`) {
		t.Errorf("the email is %s", data)
	}

	smtp.Answer("RCPT", "550 no such person")
	answer := ada.want(http.StatusBadGateway, "POST", send, `{"token":"`+token+`"}`)
	if text := answer.at("errorMessages", 0).(string); !strings.Contains(text, "no such person") {
		t.Errorf("the answer is %q", text)
	}
}

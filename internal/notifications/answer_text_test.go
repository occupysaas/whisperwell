package notifications

import (
	"net/mail"
	"strings"
	"testing"
)

func TestReadAnswer(t *testing.T) {
	marks := []string{"=== Write your"}
	ours := "=== Write your answer above this line ===\n\nNew messages in Lobby\n"
	quoted := "> " + strings.ReplaceAll(strings.TrimSpace(ours), "\n", "\n> ") + "\n"
	for name, c := range map[string]struct{ raw, want string }{
		"plain":             {"\nYes, at noon.\n", "Yes, at noon."},
		"quoted below":      {"\nYes.\n\nSee you: 12\n\nOn Fri, 1 Jan 2027 at 10:00, Whisperwell <\nw+1@example.com> wrote:\n\n" + quoted, "Yes.\n\nSee you: 12"},
		"another language":  {"\nJa.\n\nAm Fr., 1. Jan. 2027 um 10:00 Uhr schrieb Whisperwell <w@example.com>:\n" + quoted, "Ja."},
		"headers below":     {"\nYes.\n\n________________________________\nVon: Whisperwell <w@example.com>\nGesendet: Freitag\nAn: Mei\nBetreff: Neu\n\n" + ours, "Yes."},
		"own list":          {"\nHi.\n\nDecision: proceed\nOwner: Mei\nDeadline: Friday\n", "Hi.\n\nDecision: proceed\nOwner: Mei\nDeadline: Friday"},
		"own list, quoted":  {"\nDecision: proceed\nOwner: Mei\nDeadline: Friday\n\n" + quoted, "Decision: proceed\nOwner: Mei\nDeadline: Friday"},
		"own colon":         {"\nPlease bring:\n\n" + quoted, "Please bring:"},
		"own colon, a time": {"\nYes.\n\nThen see you at 12:\n\n" + quoted, "Yes.\n\nThen see you at 12:"},
		"own quote kept":    {"\n> Lunch?\nYes.\n", "> Lunch?\nYes."},
		"signature":         {"\nYes.\n-- \nMei Tanaka\n", "Yes."},
		"nothing":           {"\n\n" + quoted, ""},
		"base64 and latin":  {"Content-Type: text/plain; charset=iso-8859-1\nContent-Transfer-Encoding: base64\n\n/GJlcg==\n", "über"},
		"quoted-printable":  {"Content-Type: text/plain; charset=utf-8\nContent-Transfer-Encoding: quoted-printable\n\n=C3=BCber al=\nles\n", "über alles"},
		"both kinds":        {"Content-Type: multipart/alternative; boundary=x\n\n--x\nContent-Type: text/plain\n\nplain\n--x\nContent-Type: text/html\n\n<p>page</p>\n--x--\n", "plain"},
		"only a page":       {"Content-Type: text/html\n\n<div>Yes <b>now</b></div><div>On 1 Jan 2027, 10:00, Ada wrote:</div><blockquote><p>=== Write your answer above this line ===</p><p>New</p></blockquote>\n", "Yes now"},
	} {
		m, err := mail.ReadMessage(strings.NewReader(strings.ReplaceAll(c.raw, "\n", "\r\n")))
		if err != nil {
			t.Fatal(name, err)
		}
		got, err := readAnswer(m, marks)
		if err != nil || got.text != c.want || got.files {
			t.Errorf("%s: %q, want %q (%v, files %v)", name, got.text, c.want, err, got.files)
		}
	}
	file := "Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nSee this\r\n--x\r\nContent-Type: image/png\r\nContent-Disposition: attachment; filename=a.png\r\n\r\nabc\r\n--x--\r\n"
	m, _ := mail.ReadMessage(strings.NewReader(file))
	if got, err := readAnswer(m, marks); err != nil || got.text != "See this" || !got.files {
		t.Error("file", got, err)
	}
	deep := "Content-Type: multipart/mixed; boundary=x\r\n\r\n" + strings.Repeat("--x\r\nContent-Type: text/plain\r\n\r\na\r\n", 200) + "--x--\r\n"
	m, _ = mail.ReadMessage(strings.NewReader(deep))
	if _, err := readAnswer(m, marks); err == nil {
		t.Error("too many parts")
	}
}

func TestReadAnswerFiles(t *testing.T) {
	read := func(raw string) (answer, error) {
		m, err := mail.ReadMessage(&whole{from: strings.NewReader(strings.ReplaceAll(raw, "\n", "\r\n"))})
		if err != nil {
			t.Fatal(err)
		}
		return readAnswer(m, nil)
	}
	inside := "Content-Type: multipart/mixed; boundary=x\n\n--x\nContent-Type: multipart/alternative; boundary=y\nContent-Disposition: attachment\n\n--y\nContent-Type: text/plain\n\nsecret\n--y--\n--x\nContent-Type: text/plain\n\nSee this\n--x--\n"
	if got, err := read(inside); err != nil || got.text != "See this" || !got.files {
		t.Error("parts in a file", got, err)
	}
	if got, err := read("\nYes" + strings.Repeat("\n", longestPart) + "No"); err == nil {
		t.Error("too long", got)
	}
	// More than we fetch: a file after the text is left out, but the text is whole.
	long := "Content-Type: multipart/mixed; boundary=x\n\n--x\nContent-Type: text/plain\n\nSee this\n--x\nContent-Disposition: attachment; filename=a\n\n" + strings.Repeat("a", largest)
	if got, err := read(long); err != nil || got.text != "See this" || !got.files {
		t.Error("large file", got, err)
	}
	if got, err := read("Content-Transfer-Encoding: base64\n\nWWVz\n" + strings.Repeat("\n", largest/2)); err == nil {
		t.Error("cut off", got)
	}
}

func TestWithoutToken(t *testing.T) {
	token := strings.Repeat("abcdefgh2", 3)[:26]
	for text, want := range map[string]string{
		"Yes.\nReply-To: w+" + token + "@example.com\n":  "Yes.",
		"Yes, w+" + strings.ToUpper(token) + "@x.org ok": "Yes, w+…@x.org ok",
		"Yes": "Yes",
	} {
		if got, safe := withoutToken(text, token); got != want || !safe {
			t.Errorf("%q: %q %v", text, got, safe)
		}
	}
	if _, safe := withoutToken("Yes\n> w+"+token[:9]+"=\n> "+token[9:]+"@x.org", token); safe {
		t.Error("a wrapped token is safe")
	}
}

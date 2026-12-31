package mail

import (
	"bytes"
	"crypto/rand"
	"html/template"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"
)

// Message is one email to one person.
type Message struct {
	To string
	// Language is what the reader chose, such as fr. English if it's unknown.
	Language string
	// Subject is shown as it is. Without one the subject is Text.
	Subject string
	Text    Phrase
	// Title is a line that people wrote, such as a channel's name.
	Title string
	// Link is where the button leads.
	Link   string
	Button Phrase
	Note   Phrase
	// Quotes are what people wrote, between Title and Link.
	Quotes []Quote
	// ReplyTo is where an answer goes, if somewhere else than to the sender. Above is then
	// the first line, which shows where the answer ends.
	ReplyTo string
	Above   Phrase
	// Stop is a page that turns these emails off. It also accepts a POST.
	Stop string
	// ID is the same if this message is sent again. Messages with the same
	// Thread are shown together.
	ID, Thread string
}

// Quote is something that someone wrote.
type Quote struct{ Name, Text string }

var page = template.Must(template.New("").Parse(`<!DOCTYPE html>
<html lang="{{.Language}}" dir="{{.Direction}}">
<head><meta charset="utf-8"><meta name="color-scheme" content="light dark"><title>{{.Subject}}</title></head>
<body style="margin:24px;max-width:560px;font-family:sans-serif;font-size:16px;line-height:1.5">
{{- with .Above}}
<p style="font-size:14px">{{.}}</p>
{{- end}}
<p>{{.Text}}</p>
{{- with .Title}}
<p style="font-size:18px;font-weight:bold"><bdi>{{.}}</bdi></p>
{{- end}}
{{- range .Quotes}}
<p style="margin:16px 0;padding-inline-start:12px;border-inline-start:4px solid #a50e13"><b><bdi>{{.Name}}</bdi></b><br><span dir="auto" style="display:block;white-space:pre-wrap;overflow-wrap:anywhere">{{.Text}}</span></p>
{{- end}}
{{- with .Link}}
<p><a href="{{.}}" style="display:inline-block;padding:12px 20px;background:#a50e13;color:#ffffff;font-weight:bold;text-decoration:none">{{$.Button}}</a></p>
{{- end}}
{{- with .Note}}
<p style="font-size:14px">{{.}}</p>
{{- end}}
{{- with .Stop}}
<p style="font-size:14px"><a href="{{.}}">{{$.StopLabel}}</a></p>
{{- end}}
</body>
</html>
`))

// build returns the message as it is sent, except for the dots that SMTP adds.
func (s *Sender) build(m Message, now time.Time) ([]byte, error) {
	if !Known(m.Language) {
		m.Language = fallback
	}
	subject := clean(m.Subject)
	if subject == "" {
		subject = clean(m.Text.text(m.Language))
	}
	id := m.ID
	if id == "" {
		id = rand.Text()
	}
	stop := Phrase{Key: "email.stop"}

	var body bytes.Buffer
	parts := multipart.NewWriter(&body)
	part := func(kind string, write func(*quotedprintable.Writer) error) error {
		w, err := parts.CreatePart(textproto.MIMEHeader{
			"Content-Type": {kind + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		if err != nil {
			return err
		}
		q := quotedprintable.NewWriter(w)
		if err := write(q); err != nil {
			return err
		}
		return q.Close()
	}
	err := part("text/plain", func(w *quotedprintable.Writer) error {
		blocks := []string{m.Text.text(m.Language)}
		if m.ReplyTo != "" {
			blocks = append([]string{m.above()}, blocks...)
		}
		if m.Title != "" {
			blocks = append(blocks, clean(m.Title))
		}
		for _, q := range m.Quotes {
			blocks = append(blocks, clean(q.Name)+":\n"+q.Text)
		}
		if m.Link != "" {
			blocks = append(blocks, m.Button.text(m.Language)+"\n"+m.Link)
		}
		if m.Note.Key != "" {
			blocks = append(blocks, m.Note.text(m.Language))
		}
		if m.Stop != "" {
			blocks = append(blocks, stop.text(m.Language)+"\n"+m.Stop)
		}
		_, err := w.Write([]byte(strings.Join(blocks, "\n\n") + "\n"))
		return err
	})
	if err == nil {
		err = part("text/html", func(w *quotedprintable.Writer) error {
			view := map[string]any{
				"Language": m.Language, "Direction": direction(m.Language), "Subject": subject,
				"Text": template.HTML(m.Text.html(m.Language)), "Title": clean(m.Title), "Quotes": m.Quotes,
				"Link": m.Link, "Button": m.Button.text(m.Language), "Stop": m.Stop, "StopLabel": stop.text(m.Language),
			}
			if m.Note.Key != "" {
				view["Note"] = template.HTML(m.Note.html(m.Language))
			}
			if m.ReplyTo != "" {
				view["Above"] = m.above()
			}
			return page.Execute(w, view)
		})
	}
	if err == nil {
		err = parts.Close()
	}
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	header := func(name, value string) { out.WriteString(name + ": " + value + "\r\n") }
	header("From", s.from.String())
	header("To", (&mail.Address{Address: m.To}).String())
	if m.ReplyTo != "" {
		header("Reply-To", (&mail.Address{Address: m.ReplyTo}).String())
	}
	// Go puts a space between the pieces of a long subject. Lines must stay short.
	header("Subject", strings.ReplaceAll(mime.BEncoding.Encode("utf-8", subject), "?= =?", "?=\r\n =?"))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", "<"+id+"@"+s.host+">")
	if m.Thread != "" {
		header("In-Reply-To", "<"+m.Thread+"@"+s.host+">")
		header("References", "<"+m.Thread+"@"+s.host+">")
	}
	if m.Stop != "" {
		header("List-Unsubscribe", "<"+m.Stop+">")
		header("List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
	}
	header("Auto-Submitted", "auto-generated")
	header("MIME-Version", "1.0")
	header("Content-Type", `multipart/alternative; boundary="`+parts.Boundary()+`"`)
	out.WriteString("\r\n")
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

// aboveMark begins the line above our text in an email that can be answered.
const aboveMark = "=== "

func (m Message) above() string { return aboveMark + m.Above.text(m.Language) + " ===" }

// Marks are the beginnings of that line in all languages. The rest can be wrapped.
func Marks(p Phrase) []string {
	var all []string
	for _, language := range languages {
		words := []rune(p.text(language.Code))
		all = append(all, aboveMark+string(words[:min(len(words), 12)]))
	}
	return all
}

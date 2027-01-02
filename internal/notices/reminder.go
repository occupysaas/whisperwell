package notices

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/markup"
)

// Reminder is what someone wanted to be reminded of. Without a Link, they can't open the
// message any more, and nothing is said of it.
type Reminder struct {
	Note, Link, Content string
	By                  Person
}

func (r Reminder) in(language string) string {
	phrase := func(key string, values map[string]string) string {
		return mail.Phrase{Key: key, Values: values}.In(language)
	}
	note := ""
	if r.Note != "" {
		note = "\n\n" + phrase("notice.reminderNote", nil) + "\n" + markup.Quote(r.Note)
	}
	if r.Link == "" {
		return phrase("notice.reminderGone", nil) + note
	}
	values := r.By.values()
	values["link"] = r.Link
	start := phrase("notice.reminder", values) + note + "\n\n" + phrase("notice.reminderText", nil) + "\n"
	// The end of the quotation has to fit too. Its fence is longer than any in the text.
	text, most := r.Content, markup.MaxContent-len([]rune(start))
	if over := len([]rune(markup.Quote(text))) - most; over > 0 {
		text = markup.Cut(text, max(len([]rune(text))-over, 100), "\n[message truncated]")
	}
	return start + markup.Quote(text)
}

// Text is what the reminder would say now, in the language of a person.
func (r Reminder) Text(ctx context.Context, tx pgx.Tx, person int64) (string, error) {
	var language string
	err := tx.QueryRow(ctx, "SELECT coalesce(language, '') FROM users WHERE user_id = $1", person).Scan(&language)
	return markup.Content(r.in(language)), err
}

// Remind sends it. The caller holds the lock on the administration.
func Remind(ctx context.Context, tx pgx.Tx, person int64, r Reminder) error {
	return tell(ctx, tx, person, person, r.in)
}

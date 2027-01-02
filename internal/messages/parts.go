package messages

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/markup"
)

// Part is a piece of a message with something to click: a text, or controls.
type Part struct {
	Text     string    `json:"text,omitempty"` // Markdown
	HTML     string    `json:"html,omitempty"`
	Controls []Control `json:"controls,omitempty"`
}

// Control is something to click or choose. Kind is Slack's name for it.
type Control struct {
	Kind    string   `json:"kind"`
	Block   string   `json:"block"`
	Action  string   `json:"action"`
	Text    string   `json:"text,omitempty"` // on a button, or while nothing is chosen
	Label   string   `json:"label,omitempty"`
	Value   string   `json:"value,omitempty"` // of a button, only for its program
	URL     string   `json:"url,omitempty"`
	Style   string   `json:"style,omitempty"`
	Options []Option `json:"options,omitempty"`
	Chosen  []string `json:"chosen,omitempty"` // values, identifiers, a date or a time
	Most    int      `json:"most,omitempty"`   // that can be chosen
	Confirm *Confirm `json:"confirm,omitempty"`
	Field   *Field   `json:"field,omitempty"` // only in forms
}

// Field is what a form says about a control, and how it can be filled in.
type Field struct {
	Name     string   `json:"name"`
	Hint     string   `json:"hint,omitempty"`
	Optional bool     `json:"optional,omitempty"`
	Tells    bool     `json:"tells,omitempty"` // each change is a click
	Lines    bool     `json:"lines,omitempty"` // several
	Decimal  bool     `json:"decimal,omitempty"`
	Shortest int      `json:"shortest,omitempty"`
	Longest  int      `json:"longest,omitempty"`
	Least    *float64 `json:"least,omitempty"`
	Greatest *float64 `json:"greatest,omitempty"`
}

// Option is one of a list.
type Option struct {
	Text  string `json:"text"`
	Hint  string `json:"hint,omitempty"`
	Value string `json:"value"`
	Group string `json:"group,omitempty"`
	URL   string `json:"url,omitempty"`
}

// Confirm is a question before a click counts.
type Confirm struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	Yes   string `json:"yes"`
	No    string `json:"no"`
	Style string `json:"style,omitempty"`
}

// Parts are those of one message, whose whole text is Text.
type Parts struct {
	Text   string
	All    []Part
	Blocks string // what the program sent
}

type partsKey struct{}

// WithParts gives the operation that changes a message its new parts.
func WithParts(ctx context.Context, p Parts) context.Context {
	return context.WithValue(ctx, partsKey{}, p)
}

// save replaces the parts of a message. A new text without any empties them, and the row stays:
// its program may go on changing the message, however old it is. What stands
// before the text in content is the link to what the message answers.
func (p Parts) save(ctx context.Context, tx pgx.Tx, id, sender int64, content string) error {
	if len(p.All) == 0 {
		_, err := tx.Exec(ctx, "UPDATE message_parts SET parts = '[]', blocks = '[]' WHERE message_id = $1", id)
		return err
	}
	all := slices.Clone(p.All)
	if link, ok := strings.CutSuffix(content, p.Text); ok && strings.TrimSpace(link) != "" {
		all = slices.Insert(all, 0, Part{Text: strings.TrimSpace(link)})
	}
	if err := Render(ctx, tx, sender, all); err != nil {
		return err
	}
	data, err := json.Marshal(all)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO message_parts(message_id, parts, blocks, rendered_version) VALUES($1, $2, $3, $4)
		ON CONFLICT (message_id) DO UPDATE SET parts = excluded.parts, blocks = excluded.blocks, rendered_version = excluded.rendered_version`, id, string(data), p.Blocks, markup.Version)
	return err
}

// Render fills in the HTML of texts.
func Render(ctx context.Context, tx pgx.Tx, sender int64, all []Part) error {
	for i := range all {
		if all[i].Text == "" {
			continue
		}
		r, err := render(ctx, tx, sender, all[i].Text)
		if err != nil {
			return err
		}
		all[i].HTML = r.HTML
	}
	return nil
}

// ForReader leaves out what only the program may know.
func ForReader(all []Part, version int32) {
	for i := range all {
		if all[i].Text != "" && slices.Contains(markup.Unsafe, version) {
			all[i].HTML = AsHTML(all[i].Text)
		}
		all[i].Text = ""
		for j := range all[i].Controls {
			if all[i].Controls[j].Kind == "button" {
				all[i].Controls[j].Value = ""
			}
		}
	}
}

// loadParts returns the parts of messages as readers get them: without the values of buttons.
func loadParts(ctx context.Context, tx pgx.Tx, ids []int64) (map[int64][]Part, error) {
	rows, err := tx.Query(ctx, "SELECT message_id, parts::text, rendered_version FROM message_parts WHERE message_id = ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	found := map[int64][]Part{}
	var id int64
	var data string
	var version int32
	_, err = pgx.ForEachRow(rows, []any{&id, &data, &version}, func() error {
		var all []Part
		if err := json.Unmarshal([]byte(data), &all); err != nil {
			return err
		}
		ForReader(all, version)
		if len(all) > 0 {
			found[id] = all
		}
		return nil
	})
	return found, err
}

// size is about how much memory the parts need.
func size(parts []Part) (n int) {
	for _, p := range parts {
		n += len(p.HTML) + 96
		for _, c := range p.Controls {
			n += 320 + len(c.Text) + len(c.Label) + len(c.URL) + len(c.Block) + len(c.Action)
			for _, o := range c.Options {
				n += 80 + len(o.Text) + len(o.Hint) + len(o.Value) + len(o.Group) + len(o.URL)
			}
		}
	}
	return n
}

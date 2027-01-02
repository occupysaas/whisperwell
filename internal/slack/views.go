package slack

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/messages"
)

const (
	eventKind  = "whisperwell_slack"
	mostStack  = 3 // forms above each other
	mostOffers = 100
)

func init() {
	methods["views.open"] = func(c *call) (answer, error) { return c.openView(false) }
	methods["views.push"] = func(c *call) (answer, error) { return c.openView(true) }
	methods["views.update"] = changeView
	methods["chat.postEphemeral"] = func(c *call) (answer, error) {
		kind, person, ok := ReadID(c.args["user"])
		if !ok || kind != Person {
			return nil, fail("user_not_in_channel")
		}
		return c.note(person)
	}
}

// view is a form that a program opened.
type view struct {
	id, bot, person int64
	page            string
	root, previous  *int64
	external        *string
	hash            string
	raw             string // as the program sent it
	parts           string
	version         int32
}

// look is what we read of a form.
type look struct {
	Type, Title, Submit, Close string
	CallbackID                 string
	External                   string
	TellClose, ClearClose      bool
}

const viewSQL = "SELECT view_id, bot_id, person, page, root_id, previous_id, external_id, hash, view::text, parts::text, rendered_version FROM slack_views WHERE "

func (v *view) fields() []any {
	return []any{&v.id, &v.bot, &v.person, &v.page, &v.root, &v.previous, &v.external, &v.hash, &v.raw, &v.parts, &v.version}
}

func (v *view) bottom() int64 {
	if v.root != nil {
		return *v.root
	}
	return v.id
}

func (v *view) look() (l look) {
	var raw struct {
		Type                 string
		Title, Submit, Close words
		CallbackID           string `json:"callback_id"`
		External             string `json:"external_id"`
		TellClose            bool   `json:"notify_on_close"`
		ClearClose           bool   `json:"clear_on_close"`
	}
	_ = json.Unmarshal([]byte(v.raw), &raw) // read checked it
	return look{raw.Type, raw.Title.Text, raw.Submit.Text, raw.Close.Text, raw.CallbackID, raw.External, raw.TellClose, raw.ClearClose}
}

// readView checks a form that a program sent, and keeps it in v.
func (c *call) readView(v *view, sent json.RawMessage) error {
	var raw struct {
		Type                 string
		Title, Submit, Close words
		Blocks               json.RawMessage
		Private              string `json:"private_metadata"`
		CallbackID           string `json:"callback_id"`
		External             string `json:"external_id"`
	}
	wrong := func(format string, args ...any) error {
		return failure{"invalid_arguments", fmt.Sprintf(format, args...)}
	}
	if json.Unmarshal(sent, &raw) != nil {
		return wrong("view has parts of the wrong kind")
	}
	long := func(s string, most int) bool { return utf8.RuneCountInString(s) > most }
	switch {
	case raw.Type != "modal":
		return wrong("this server only has views of the type modal")
	case strings.TrimSpace(raw.Title.Text) == "" || long(raw.Title.Text, 24):
		return wrong("the title needs 1 to 24 characters")
	case long(raw.Submit.Text, 24) || long(raw.Close.Text, 24):
		return wrong("submit and close can have 24 characters")
	case long(raw.Private, 3000) || long(raw.CallbackID, 255) || long(raw.External, 255):
		return wrong("private_metadata, callback_id or external_id is too long")
	}
	parts, blocks, lost, err := readParts(string(raw.Blocks), true)
	if err != nil {
		var f failure
		if errors.As(err, &f) {
			return failure{"invalid_arguments", f.why}
		}
		return err
	}
	for _, kind := range lost {
		c.warned = append(c.warned, "elements of the type "+markup.Cut(kind, 60, "…")+" aren't shown on this server")
	}
	fields := slices.ContainsFunc(parts, func(p messages.Part) bool {
		return slices.ContainsFunc(p.Controls, func(one messages.Control) bool { return one.Field != nil })
	})
	if fields && raw.Submit.Text == "" {
		return wrong("a view with input blocks needs submit")
	}
	if blocks == "" {
		blocks = "[]"
	}
	for i := range parts {
		if parts[i].Text != "" {
			text, err := c.markdown(parts[i].Text)
			if err != nil {
				return err
			}
			parts[i].Text = strings.TrimSpace(text)
		}
	}
	whole := map[string]json.RawMessage{}
	if err := json.Unmarshal(sent, &whole); err != nil {
		return err
	}
	whole["blocks"] = json.RawMessage(blocks)
	data, err := json.Marshal(whole)
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	if err := pgx.BeginFunc(ctx, c.DB, func(tx pgx.Tx) error { return messages.Render(ctx, tx, c.user.ID, parts) }); err != nil {
		return err
	}
	shown, err := json.Marshal(parts)
	v.raw, v.parts, v.version = string(data), string(shown), markup.Version
	v.hash = fmt.Sprintf("%d.%s", time.Now().Unix(), rand.Text()[:8])
	if v.external = nil; raw.External != "" {
		v.external = &raw.External
	}
	return err
}

// keep saves a new form, or a new version of one.
func (c *call) keep(tx pgx.Tx, v *view) error {
	var err error
	if v.id == 0 {
		err = tx.QueryRow(c.r.Context(), `INSERT INTO slack_views(bot_id, person, page, root_id, previous_id, external_id, hash, view, parts, rendered_version)
			VALUES($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) ON CONFLICT DO NOTHING RETURNING view_id`, v.bot, v.person, v.page, v.root, v.previous, v.external, v.hash, v.raw, v.parts, v.version).Scan(&v.id)
	} else {
		err = tx.QueryRow(c.r.Context(), `UPDATE slack_views SET external_id = $2, hash = $3, view = $4, parts = $5, rendered_version = $6
			WHERE view_id = $1 AND NOT EXISTS (SELECT FROM slack_views o WHERE o.bot_id = slack_views.bot_id AND o.external_id = $2 AND o.view_id <> $1) RETURNING view_id`, v.id, v.external, v.hash, v.raw, v.parts, v.version).Scan(&v.id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return failure{"duplicate_external_id", "another view has this external_id"}
	}
	return err
}

// above makes v stand on another form.
func (c *call) above(tx pgx.Tx, v *view, below int64) error {
	ctx := c.r.Context()
	var first, count int64
	err := tx.QueryRow(ctx, `SELECT view_id FROM slack_views WHERE bot_id = $2 AND person = $3
		AND view_id = (SELECT coalesce(root_id, view_id) FROM slack_views WHERE view_id = $1) FOR UPDATE`, below, v.bot, v.person).Scan(&first)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail("not_found")
	}
	if err != nil {
		return err
	}
	// Whoever adds another one waits for the lock, so this counts all of them.
	var there bool
	if err := tx.QueryRow(ctx, "SELECT count(*), coalesce(bool_or(view_id = $2), false) FROM slack_views WHERE view_id = $1 OR root_id = $1", first, below).Scan(&count, &there); err != nil {
		return err
	}
	if !there {
		return fail("not_found")
	}
	if count >= mostStack {
		return fail("push_limit_reached")
	}
	v.root, v.previous = &first, &below
	return nil
}

// trigger makes what opens one form.
func (s *Service) trigger(ctx context.Context, bot, person int64, page string, in *int64) (string, error) {
	token := rand.Text() + rand.Text()
	hash := sha256.Sum256([]byte(token))
	_, err := s.DB.Exec(ctx, "INSERT INTO slack_triggers(trigger_hash, bot_id, person, page, view_id) VALUES($1, $2, $3, $4, $5)", hash[:], bot, person, markup.Cut(page, 100, ""), in)
	return token, err
}

func (c *call) openView(push bool) (answer, error) {
	if c.args["trigger_id"] == "" {
		return nil, failure{"invalid_arguments", "trigger_id is needed"}
	}
	var v view
	v.bot = c.user.ID
	if err := c.readView(&v, json.RawMessage(c.args["view"])); err != nil {
		return nil, err
	}
	ctx, hash := c.r.Context(), sha256.Sum256([]byte(c.args["trigger_id"]))
	err := c.Auth.Begin(ctx, func(tx pgx.Tx) error {
		v.id = 0 // it may run again
		var in *int64
		err := tx.QueryRow(ctx, "DELETE FROM slack_triggers WHERE trigger_hash = $1 AND bot_id = $2 AND made_at > clock_timestamp() - interval '10 seconds' RETURNING person, page, view_id", hash[:], c.user.ID).Scan(&v.person, &v.page, &in)
		if errors.Is(err, pgx.ErrNoRows) {
			return fail("expired_trigger_id")
		}
		if err != nil {
			return err
		}
		if push {
			if in == nil {
				return failure{"invalid_arguments", "this trigger_id isn't from a view"}
			}
			if err := c.above(tx, &v, *in); err != nil {
				return err
			}
		}
		if err := c.keep(tx, &v); err != nil {
			return err
		}
		return tell(ctx, tx, "view", v.id, v.person)
	})
	if err != nil {
		return nil, err
	}
	return answer{"view": v.show(nil)}, nil
}

func tell(ctx context.Context, tx pgx.Tx, what string, id, person int64) error {
	_, err := tx.Exec(ctx, "INSERT INTO events(kind, op, object_id, people) VALUES($1, $2, $3, ARRAY[$4::bigint])", eventKind, what, id, person)
	return err
}

func changeView(c *call) (answer, error) {
	where, by := "external_id = $2", any(c.args["external_id"])
	if c.args["view_id"] != "" {
		n, err := viewID(c.args["view_id"])
		if err != nil {
			return nil, err
		}
		where, by = "view_id = $2", n
	} else if by == "" {
		return nil, failure{"invalid_arguments", "view_id or external_id is needed"}
	}
	var fresh view
	if err := c.readView(&fresh, json.RawMessage(c.args["view"])); err != nil {
		return nil, err
	}
	ctx := c.r.Context()
	var v view
	err := c.Auth.Begin(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, viewSQL+"bot_id = $1 AND "+where+" FOR UPDATE", c.user.ID, by).Scan(v.fields()...)
		if errors.Is(err, pgx.ErrNoRows) {
			return fail("not_found")
		}
		if err != nil {
			return err
		}
		if c.args["hash"] != "" && c.args["hash"] != v.hash {
			return fail("hash_conflict")
		}
		v.raw, v.parts, v.version, v.hash, v.external = fresh.raw, fresh.parts, fresh.version, fresh.hash, fresh.external
		if err := c.keep(tx, &v); err != nil {
			return err
		}
		return tell(ctx, tx, "view", v.id, v.person)
	})
	if err != nil {
		return nil, err
	}
	return answer{"view": v.show(nil)}, nil
}

func viewID(id string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(id, "V"), 10, 64)
	if err != nil || !strings.HasPrefix(id, "V") {
		return 0, fail("not_found")
	}
	return n, nil
}

func nameView(id int64) string { return fmt.Sprintf("V%09d", id) }

// show is a form as its program gets it.
func (v *view) show(state answer) answer {
	out := answer{"private_metadata": "", "callback_id": "", "external_id": "", "submit": nil, "close": nil, "clear_on_close": false, "notify_on_close": false}
	_ = json.Unmarshal([]byte(v.raw), &out)
	if state == nil {
		state = answer{}
	}
	out["id"], out["team_id"], out["hash"], out["app_id"], out["bot_id"], out["app_installed_team_id"] = nameView(v.id), teamID, v.hash, ID(App, v.bot), ID(Bot, v.bot), teamID
	out["state"], out["root_view_id"], out["previous_view_id"] = answer{"values": state}, nameView(v.bottom()), nil
	if v.previous != nil {
		out["previous_view_id"] = nameView(*v.previous)
	}
	return out
}

// forPage is a form as the web app gets it.
func (v *view) forPage() (*api.SlackView, error) {
	var parts []messages.Part
	if err := json.Unmarshal([]byte(v.parts), &parts); err != nil {
		return nil, err
	}
	messages.ForReader(parts, v.version)
	l := v.look()
	out := &api.SlackView{Id: v.id, Bot: v.bot, Title: l.Title, Previous: v.previous, Clears: l.ClearClose, Parts: []map[string]any{}}
	if l.Submit != "" {
		out.Submit = &l.Submit
	}
	if l.Close != "" {
		out.Close = &l.Close
	}
	data, err := json.Marshal(parts)
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(data, &out.Parts)
}

// Live tells the windows of a person about forms and messages that only they see.
func (s *Service) Live(live *events.Service) {
	// Each event has one person, and goes to nobody else.
	live.Kind(eventKind, func(ctx context.Context, tx pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
		if c.Op == "note" {
			var bot int64
			var channel *int64
			var people []int64
			var topic *string
			var html string
			err := tx.QueryRow(ctx, `SELECT bot_id, channel_id, (SELECT people FROM conversations c WHERE c.conversation_id = n.conversation_id), topic, html FROM slack_notes n WHERE note_id = $1`, c.Object).
				Scan(&bot, &channel, &people, &topic, &html)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, nil
			}
			return []map[string]any{{"op": "note", "note": map[string]any{"id": c.Object, "bot": bot, "channel": channel, "people": people, "topic": topic, "html": html}}}, err
		}
		var v view
		err := tx.QueryRow(ctx, viewSQL+"view_id = $1", c.Object).Scan(v.fields()...)
		if errors.Is(err, pgx.ErrNoRows) { // it was closed since
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		shown, err := v.forPage()
		return []map[string]any{{"op": "view", "window": v.page, "view": shown}}, err
	})
}

// mine finds a form that u has open.
func (s *Service) mine(r *http.Request, u auth.User) (v view, err error) {
	err = s.DB.QueryRow(r.Context(), viewSQL+"view_id = $1 AND person = $2", httpapi.ID(r, "viewId"), u.ID).Scan(v.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNoPart
	}
	return v, err
}

func (s *Service) clickView(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[api.SlackClick](w, r)
	if err != nil {
		return err
	}
	done, ok := s.waits(u.ID)
	if !ok {
		return errWait
	}
	defer done()
	v, err := s.mine(r, u)
	if err != nil {
		return err
	}
	who := &call{Service: s, w: nowhere{}, r: r, user: u, args: map[string]string{}}
	who.from = "V" + num(v.id)
	action, state, err := who.used(v.parts, v.bot, in)
	if err != nil {
		return err
	}
	trigger, err := s.trigger(r.Context(), v.bot, u.ID, v.page, &v.id)
	if err != nil {
		return err
	}
	out := about("block_actions", v.bot, u)
	out["container"], out["view"], out["actions"], out["trigger_id"] = answer{"type": "view", "view_id": nameView(v.id)}, v.show(state), []answer{action}, trigger
	if _, err = s.ask(r.Context(), v.bot, out); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) submitView(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[api.SlackState](w, r)
	if err != nil {
		return err
	}
	done, ok := s.waits(u.ID)
	if !ok {
		return errWait
	}
	defer done()
	v, err := s.mine(r, u)
	if err != nil {
		return err
	}
	if v.look().Submit == "" {
		return errNoPart
	}
	who := &call{Service: s, w: nowhere{}, r: r, user: u, args: map[string]string{}}
	var parts []messages.Part
	if err := json.Unmarshal([]byte(v.parts), &parts); err != nil {
		return err
	}
	for _, p := range parts {
		for _, c := range p.Controls {
			if c.Field == nil || c.Field.Optional {
				continue
			}
			values := c.Chosen
			for _, one := range in.State {
				if one.Block == c.Block && one.Action == c.Action {
					values = one.Values
				}
			}
			if len(values) == 0 || strings.TrimSpace(values[0]) == "" {
				return httpapi.Fail(http.StatusBadRequest, "Something that is needed is empty.")
			}
		}
	}
	who.from = "V" + num(v.id)
	state, err := who.state(parts, v.bot, in.State)
	if err != nil {
		return err
	}
	ctx := r.Context()
	// Sent twice at once, it reaches the program only once: it may be an approval.
	took, err := s.DB.Exec(ctx, "UPDATE slack_views SET sent_at = clock_timestamp() WHERE view_id = $1 AND hash = $2 AND (sent_at IS NULL OR sent_at < clock_timestamp() - interval '20 seconds')", v.id, v.hash)
	if err != nil {
		return err
	}
	if took.RowsAffected() == 0 {
		return errWait
	}
	defer func() {
		short, cancel := context.WithTimeout(context.WithoutCancel(ctx), patience)
		defer cancel()
		if _, err := s.DB.Exec(short, "UPDATE slack_views SET sent_at = NULL WHERE view_id = $1", v.id); err != nil {
			slog.Error("a form can't be sent for a moment", "error", err)
		}
	}()
	trigger, err := s.trigger(ctx, v.bot, u.ID, v.page, nil)
	if err != nil {
		return err
	}
	out := about("view_submission", v.bot, u)
	out["view"], out["trigger_id"], out["response_urls"] = v.show(state), trigger, []any{}
	back, err := s.ask(ctx, v.bot, out)
	if err != nil {
		return err
	}
	next, err := s.follow(ctx, v, parts, back)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, next)
	return nil
}

// follow is what the program says about a form that it got.
func (s *Service) follow(ctx context.Context, v view, parts []messages.Part, back json.RawMessage) (out api.SlackNext, err error) {
	var said struct {
		Action string            `json:"response_action"`
		Errors map[string]string `json:"errors"`
		View   json.RawMessage   `json:"view"`
	}
	switch text := strings.TrimSpace(string(back)); text {
	case "", "null", `""`: // all is well
	default: // a page with an error, for example, must not close the form
		if !strings.HasPrefix(text, "{") || json.Unmarshal(back, &said) != nil {
			return out, errSilent
		}
	}
	switch said.Action {
	case "":
		_, err = s.DB.Exec(ctx, "DELETE FROM slack_views WHERE view_id = $1", v.id)
		return api.SlackNext{Next: "close"}, err
	case "clear":
		_, err = s.DB.Exec(ctx, "DELETE FROM slack_views WHERE view_id = $1 OR root_id = $1", v.bottom())
		return api.SlackNext{Next: "clear"}, err
	case "errors":
		shown := map[string]string{}
		for _, p := range parts {
			for _, c := range p.Controls {
				if text := said.Errors[c.Block]; c.Field != nil && text != "" {
					shown[c.Block] = markup.Cut(text, 1000, "…")
				}
			}
		}
		if len(shown) == 0 { // nobody would know what is wrong
			return out, errSilent
		}
		return api.SlackNext{Next: "errors", Errors: &shown}, nil
	case "update", "push":
		c, err := s.as(ctx, v.bot)
		if err != nil {
			return out, err
		}
		if c == nil {
			return out, errDeaf
		}
		fresh := view{bot: v.bot, person: v.person, page: v.page}
		if said.Action == "update" {
			fresh.id, fresh.root, fresh.previous = v.id, v.root, v.previous
		}
		if err := c.readView(&fresh, said.View); err != nil {
			return out, orWrong(err, errSilent)
		}
		id := fresh.id
		err = s.Auth.Begin(ctx, func(tx pgx.Tx) error {
			if fresh.id = id; said.Action == "push" {
				if err := c.above(tx, &fresh, v.id); err != nil {
					return err
				}
			}
			return c.keep(tx, &fresh)
		})
		if err != nil {
			return out, orWrong(err, errSilent)
		}
		out.Next = api.SlackNextNext(said.Action)
		out.View, err = fresh.forPage()
		return out, err
	}
	return out, errSilent
}

func (s *Service) closeView(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[api.SlackClose](w, r)
	if err != nil {
		return err
	}
	v, err := s.mine(r, u)
	if err != nil {
		return err
	}
	ctx, all := r.Context(), in.All || v.look().ClearClose
	if _, err := s.DB.Exec(ctx, "DELETE FROM slack_views WHERE view_id = $1 OR $2 AND (view_id = $3 OR root_id = $3)", v.id, all, v.bottom()); err != nil {
		return err
	}
	if v.look().TellClose {
		out := about("view_closed", v.bot, u)
		out["view"], out["is_cleared"] = v.show(nil), all
		// Nobody waits for what it says.
		if _, err := s.ask(ctx, v.bot, out); err != nil && !errors.Is(err, errSilent) && !errors.Is(err, errDeaf) {
			return err
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// options asks a program what someone can choose in a list of its own.
func (s *Service) options(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[api.SlackSearch](w, r)
	if err != nil {
		return err
	}
	done, ok := s.waits(u.ID)
	if !ok {
		return errWait
	}
	defer done()
	ctx := r.Context()
	var bot int64
	var raw, from string
	out := answer{}
	switch {
	case in.ViewId != nil:
		r.SetPathValue("viewId", num(*in.ViewId))
		v, err := s.mine(r, u)
		if err != nil {
			return err
		}
		bot, raw, from = v.bot, v.parts, "V"+num(v.id)
		out["container"], out["view"] = answer{"type": "view", "view_id": nameView(v.id)}, v.show(nil)
	case in.MessageId != nil:
		var sent time.Time
		var channel *int64
		var conversation *int64
		var archived bool
		err := s.DB.QueryRow(ctx, `SELECT m.sender_id, p.parts::text, m.sent_at, m.channel_id, m.conversation_id, coalesce(c.archived, false)
			FROM messages m JOIN message_parts p USING (message_id) LEFT JOIN channels c USING (channel_id)
			WHERE m.message_id = $1 AND m.message_id IN (SELECT may_read($2, ARRAY[$1::bigint]))`, *in.MessageId, u.ID).Scan(&bot, &raw, &sent, &channel, &conversation, &archived)
		if errors.Is(err, pgx.ErrNoRows) || archived {
			return errNoPart
		}
		if err != nil {
			return err
		}
		_, p, err := s.placeOf(ctx, bot, channel, conversation)
		if err != nil {
			return err
		}
		from = "M" + num(*in.MessageId)
		where := answer{"type": "message", "message_ts": TS(sent, *in.MessageId), "is_ephemeral": false, "channel_id": p.id()}
		out["container"] = where
	default:
		return errNoPart
	}
	var parts []messages.Part
	if err := json.Unmarshal([]byte(raw), &parts); err != nil {
		return err
	}
	control := find(parts, in.Block, in.Action)
	if control == nil || !strings.HasSuffix(control.Kind, "external_select") {
		return errNoPart
	}
	for name, value := range about("block_suggestion", bot, u) {
		out[name] = value
	}
	out["block_id"], out["action_id"], out["value"] = control.Block, control.Action, markup.Cut(in.Text, 200, "")
	back, err := s.ask(ctx, bot, out)
	if err != nil {
		return err
	}
	var said rawElement
	if json.Unmarshal(back, &said) != nil {
		return errSilent
	}
	offer := messages.Control{Kind: "static_select"}
	if len(said.Options)+len(said.Groups) > 0 {
		if err := said.options(&offer, mostOffers); err != nil {
			return errSilent
		}
	}
	list := api.SlackOptions{}
	list.Options = append(list.Options, make([]struct {
		Group *string `json:"group,omitempty"`
		Text  string  `json:"text"`
		Value string  `json:"value"`
	}, len(offer.Options))...)
	var values, labels []string
	for i, o := range offer.Options {
		list.Options[i].Text, list.Options[i].Value = o.Text, o.Value
		if o.Group != "" {
			list.Options[i].Group = &o.Group
		}
		if strings.ContainsRune(o.Text+o.Value, 0) {
			return errSilent
		}
		values, labels = append(values, o.Value), append(labels, o.Text)
	}
	if _, err := s.DB.Exec(ctx, `INSERT INTO slack_offers(bot_id, person, source, block, action, value, label) SELECT $1, $2, $3, $4, $5, v, l FROM unnest($6::text[], $7::text[]) o(v, l)
		ON CONFLICT (bot_id, person, source, block, action, value) DO UPDATE SET label = excluded.label, made_at = excluded.made_at`, bot, u.ID, from, control.Block, control.Action, values, labels); err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, list)
	return nil
}

// note says something to one person, in the windows that they have open now.
func (c *call) note(person int64) (answer, error) {
	content, err := c.content()
	if err != nil {
		return nil, err
	}
	if c.parts.All != nil {
		c.parts = messages.Parts{}
		c.warned = append(c.warned, "buttons and lists aren't shown in messages for one person on this server")
	}
	p, in, err := c.draft(content)
	if err != nil {
		return nil, err
	}
	if len([]rune(content)) > in.Most() {
		return nil, fail("msg_too_long")
	}
	ctx := c.r.Context()
	var id int64
	var at time.Time
	err = c.Auth.Begin(ctx, func(tx pgx.Tx) error {
		var inside bool
		if p.people != nil {
			inside = slices.Contains(p.people, person)
		} else if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM subscriptions JOIN users USING (user_id) WHERE channel_id = $1 AND user_id = $2 AND subscriptions.active AND users.active)", p.ID, person).Scan(&inside); err != nil {
			return err
		}
		if !inside {
			return fail("user_not_in_channel")
		}
		// Who may not post there can't say something to each person instead. It begins no topic.
		if p.people == nil {
			var why string
			if err := tx.QueryRow(ctx, "SELECT why_not_send($1, $2, 'x')", c.user.ID, p.ID).Scan(&why); err != nil {
				return err
			}
			if !slices.Contains([]string{"", "topic", "no empty topic", "only empty topic"}, why) {
				return fail("restricted_action")
			}
		}
		all := []messages.Part{{Text: content}}
		if err := messages.Render(ctx, tx, c.user.ID, all); err != nil {
			return err
		}
		var channel *int64
		if p.people == nil {
			channel = &p.ID
		}
		err := tx.QueryRow(ctx, `INSERT INTO slack_notes(bot_id, person, channel_id, conversation_id, topic, html)
			VALUES($1, $2, $3, (SELECT conversation_id FROM conversations WHERE $3::bigint IS NULL AND people = $4), (SELECT topic FROM messages WHERE message_id = $5 AND channel_id = $3), $6) RETURNING note_id, made_at`,
			c.user.ID, person, channel, p.people, in.Answers, all[0].HTML).Scan(&id, &at)
		if err != nil {
			return err
		}
		return tell(ctx, tx, "note", id, person)
	})
	if err != nil {
		return nil, err
	}
	return answer{"message_ts": TS(at, id)}, nil
}

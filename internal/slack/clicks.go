package slack

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/messages"
)

const (
	answerAddress = "/slack/actions/"
	mostAnswers   = 5 // at one address, for half an hour
	mostChosen    = 100
	latestMoment  = 9_999_999_999 // in Unix time, as at Slack
	mostClicks    = 3             // of one person that wait for a program, at this server
)

var (
	errDeaf   = httpapi.Fail(http.StatusConflict, "The program of this bot isn't set up to get answers.")
	errSilent = httpapi.Fail(http.StatusGatewayTimeout, "The program of this bot didn't answer.")
	errWait   = httpapi.Fail(http.StatusTooManyRequests, "Wait until the program answers.")
	errNoPart = httpapi.Fail(http.StatusNotFound, "There is nothing to click here any more.")
)

// as makes calls with the rights of this bot, or is nil if it's turned off.
func (s *Service) as(ctx context.Context, id int64) (*call, error) {
	user, ok, err := s.Auth.Bot(ctx, id)
	if err != nil || !ok {
		return nil, err
	}
	at, err := url.Parse(s.Site)
	if err != nil {
		return nil, err
	}
	r := (&http.Request{Method: http.MethodPost, URL: at, Host: at.Host, Header: http.Header{}, Body: http.NoBody}).WithContext(ctx)
	return &call{Service: s, w: nowhere{}, r: r, user: user, args: map[string]string{}}, nil
}

// holds is the place of a message, which is in a channel or in a conversation.
func (c *call) holds(channel, conversation *int64) (place, error) {
	if channel != nil {
		return c.placeAt(Channel, *channel)
	}
	p, err := c.placeAt(Direct, *conversation)
	if errors.Is(err, fail("channel_not_found")) {
		p, err = c.placeAt(Group, *conversation)
	}
	return p, err
}

// placeOf is where a message of this bot stands, if the bot is still there.
func (s *Service) placeOf(ctx context.Context, bot int64, channel, conversation *int64) (*call, place, error) {
	c, err := s.as(ctx, bot)
	if err != nil {
		return nil, place{}, err
	}
	if c == nil {
		return nil, place{}, errDeaf
	}
	p, err := c.holds(channel, conversation)
	return c, p, orWrong(err, errDeaf)
}

// click is when someone uses a control in a message.
func (s *Service) click(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[api.SlackClick](w, r)
	if err != nil {
		return err
	}
	if u.BotType != 0 {
		return httpapi.Fail(http.StatusForbidden, "Only people can click.")
	}
	done, ok := s.waits(u.ID)
	if !ok {
		return errWait
	}
	defer done()
	ctx, id := r.Context(), httpapi.ID(r, "messageId")
	var bot int64
	var channel, conversation *int64
	var archived bool
	var raw, blocks string
	err = s.DB.QueryRow(ctx, `SELECT m.sender_id, m.channel_id, m.conversation_id, coalesce(c.archived, false), p.parts::text, p.blocks::text
		FROM messages m JOIN message_parts p USING (message_id) LEFT JOIN channels c USING (channel_id)
		WHERE m.message_id = $1 AND m.message_id IN (SELECT may_read($2, ARRAY[$1::bigint]))`, id, u.ID).Scan(&bot, &channel, &conversation, &archived, &raw, &blocks)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNoPart
	}
	if err != nil {
		return err
	}
	if archived {
		return httpapi.Fail(http.StatusForbidden, "This channel is archived.")
	}
	who := &call{Service: s, w: nowhere{}, r: r, user: u, args: map[string]string{}, from: "M" + num(id)}
	action, state, err := who.used(raw, bot, in)
	if err != nil {
		return err
	}

	program, p, err := s.placeOf(ctx, bot, channel, conversation)
	if err != nil {
		return err
	}
	m, err := program.message(p, id)
	if err != nil {
		return err
	}
	m["blocks"] = json.RawMessage(blocks)
	token := rand.Text() + rand.Text()
	hash := sha256.Sum256([]byte(token))
	if _, err := s.DB.Exec(ctx, "INSERT INTO slack_answers(answer_hash, bot_id, message_id, person) VALUES($1, $2, $3, $4)", hash[:], bot, id, u.ID); err != nil {
		return err
	}
	place := answer{"id": p.id(), "name": p.Name}
	if p.people != nil {
		place["name"] = "directmessage"
	}
	trigger, err := s.trigger(ctx, bot, u.ID, in.Window, nil)
	if err != nil {
		return err
	}
	out := about("block_actions", bot, u)
	out["container"] = answer{"type": "message", "message_ts": m["ts"], "channel_id": p.id(), "is_ephemeral": false}
	out["channel"], out["message"], out["state"], out["actions"] = place, m, answer{"values": state}, []answer{action}
	out["response_url"], out["trigger_id"] = program.site()+answerAddress+token, trigger
	_, err = s.ask(ctx, bot, out)
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// used checks a click against the parts that the server saved, and writes what was used and
// what is chosen in all of them as Slack does.
func (c *call) used(raw string, bot int64, in api.SlackClick) (action, state answer, err error) {
	var parts []messages.Part
	if err := json.Unmarshal([]byte(raw), &parts); err != nil {
		return nil, nil, err
	}
	control := find(parts, in.Block, in.Action)
	if control == nil {
		return nil, nil, errNoPart
	}
	if action, err = c.chose(*control, bot, in.Values); err != nil {
		return nil, nil, err
	}
	now := time.Now()
	action["block_id"], action["action_id"], action["action_ts"] = control.Block, control.Action, fmt.Sprintf("%d.%06d", now.Unix(), now.Nanosecond()/1000)
	state, err = c.state(parts, bot, append(in.State, api.SlackChoice{Block: in.Block, Action: in.Action, Values: in.Values}))
	return action, state, err
}

// state is what is chosen everywhere: the last of each control, or else what was from the start.
func (c *call) state(parts []messages.Part, bot int64, all []api.SlackChoice) (answer, error) {
	state := answer{}
	note := func(from *messages.Control, values []string) error {
		if from == nil || from.Kind == "button" || from.Kind == "overflow" {
			return nil
		}
		value, err := c.chose(*from, bot, values)
		if err != nil {
			return err
		}
		if state[from.Block] == nil {
			state[from.Block] = answer{}
		}
		state[from.Block].(answer)[from.Action] = value
		return nil
	}
	said := map[*messages.Control]bool{}
	for _, one := range all {
		from := find(parts, one.Block, one.Action)
		if err := note(from, one.Values); err != nil {
			return nil, err
		}
		said[from] = true
	}
	for _, p := range parts {
		for i := range p.Controls {
			from := &p.Controls[i]
			if !said[from] && note(from, from.Chosen) != nil { // perhaps of someone who isn't there any more
				if err := note(from, nil); err != nil {
					return nil, err
				}
			}
		}
	}
	return state, nil
}

// whoever is a person as programs learn of them.
func whoever(u auth.User) answer {
	return answer{"id": ID(Person, u.ID), "username": handle(u.DisplayName), "name": handle(u.DisplayName), "team_id": teamID}
}

// about is what every question to a program has.
func about(kind string, bot int64, u auth.User) answer {
	return answer{"type": kind, "team": answer{"id": teamID, "domain": "whisperwell"}, "user": whoever(u), "api_app_id": ID(App, bot), "token": "", "enterprise": nil, "is_enterprise_install": false}
}

// waits counts the clicks of someone that wait for an answer.
func (s *Service) waits(person int64) (done func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clicks[person] >= mostClicks {
		return nil, false
	}
	if s.clicks == nil {
		s.clicks = map[int64]int{}
	}
	s.clicks[person]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.clicks[person]--; s.clicks[person] == 0 {
			delete(s.clicks, person)
		}
	}, true
}

func find(parts []messages.Part, block, action string) *messages.Control {
	for _, p := range parts {
		for i, c := range p.Controls {
			if c.Block == block && c.Action == action {
				return &p.Controls[i]
			}
		}
	}
	return nil
}

func plainText(s string) answer { return answer{"type": "plain_text", "text": s, "emoji": true} }

// chose checks what someone chose in a control, and writes it as Slack does. What the page
// says about the control itself doesn't count.
func (c *call) chose(from messages.Control, bot int64, values []string) (answer, error) {
	wrong := httpapi.Fail(http.StatusBadRequest, "This can't be chosen.")
	out := answer{"type": from.Kind}
	if from.Kind == "button" {
		out["text"] = plainText(from.Text)
		if from.Value != "" {
			out["value"] = from.Value
		}
		if from.Style != "" {
			out["style"] = from.Style
		}
		return out, nil
	}
	several := strings.HasPrefix(from.Kind, "multi_") || from.Kind == "checkboxes"
	most := 1
	if several {
		if most = mostChosen; from.Most > 0 {
			most = min(most, from.Most)
		}
	}
	if len(values) > most {
		return nil, wrong
	}
	if slices.Contains(fields, from.Kind) {
		text, err := written(from, values)
		if err != nil {
			return nil, err
		}
		out["value"] = text
		return out, nil
	}
	all := []any{}
	var name string
	for i, value := range values {
		if slices.Contains(values[:i], value) {
			return nil, wrong
		}
		n, _ := strconv.ParseInt(value, 10, 64)
		var one any
		switch kind := strings.TrimPrefix(from.Kind, "multi_"); kind {
		case "static_select", "radio_buttons", "checkboxes", "overflow":
			j := slices.IndexFunc(from.Options, func(o messages.Option) bool { return o.Value == value })
			if j < 0 {
				return nil, wrong
			}
			o := answer{"text": plainText(from.Options[j].Text), "value": value}
			if from.Options[j].Hint != "" {
				o["description"] = plainText(from.Options[j].Hint)
			}
			one = o
		case "users_select":
			if _, err := c.person(ID(Person, n)); err != nil {
				return nil, orWrong(err, wrong)
			}
			one = ID(Person, n)
		case "channels_select", "conversations_select":
			if _, err := c.placeAt(Channel, n); err != nil {
				return nil, orWrong(err, wrong)
			}
			one = ID(Channel, n)
		case "datepicker":
			if _, err := time.Parse(time.DateOnly, value); err != nil {
				return nil, wrong
			}
			one = value
		case "timepicker":
			if _, err := time.Parse("15:04", value); err != nil {
				return nil, wrong
			}
			one = value
		case "datetimepicker":
			if n <= 0 || n > latestMoment {
				return nil, wrong
			}
			one = n
		case "external_select":
			var label string
			err := c.DB.QueryRow(c.r.Context(), "SELECT label FROM slack_offers WHERE bot_id = $1 AND person = $2 AND source = $3 AND block = $4 AND action = $5 AND value = $6", bot, c.user.ID, c.from, from.Block, from.Action, value).Scan(&label)
			if errors.Is(err, pgx.ErrNoRows) {
				if j := slices.IndexFunc(from.Options, func(o messages.Option) bool { return o.Value == value }); j >= 0 { // from the start
					label, err = from.Options[j].Text, nil
				} else {
					return nil, wrong
				}
			}
			if err != nil {
				return nil, err
			}
			one = answer{"text": plainText(label), "value": value}
		default:
			return nil, wrong
		}
		all = append(all, one)
	}
	switch strings.TrimPrefix(from.Kind, "multi_") {
	case "users_select":
		name = "selected_user"
	case "channels_select":
		name = "selected_channel"
	case "conversations_select":
		name = "selected_conversation"
	case "datepicker":
		name = "selected_date"
	case "timepicker":
		name = "selected_time"
	case "datetimepicker":
		name = "selected_date_time"
	default:
		name = "selected_option"
	}
	switch {
	case several:
		out[name+"s"] = all
	case len(all) == 1:
		out[name] = all[0]
	default:
		out[name] = nil
	}
	return out, nil
}

// written checks a text in a form. Nothing is nil, as at Slack.
func written(from messages.Control, values []string) (any, error) {
	wrong := httpapi.Fail(http.StatusBadRequest, "This can't be entered here.")
	if len(values) == 0 || len(values) == 1 && values[0] == "" {
		return nil, nil
	}
	f := from.Field
	if len(values) > 1 || f == nil {
		return nil, wrong
	}
	text, n := values[0], utf8.RuneCountInString(values[0])
	if n > mostField || f.Longest > 0 && n > f.Longest || n < f.Shortest {
		return nil, wrong
	}
	switch from.Kind {
	case "number_input":
		n, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || !f.Decimal && n != math.Trunc(n) || f.Least != nil && n < *f.Least || f.Greatest != nil && n > *f.Greatest {
			return nil, wrong
		}
	case "email_text_input":
		if a, err := mail.ParseAddress(text); err != nil || a.Address != text {
			return nil, wrong
		}
	case "url_text_input":
		if !webAddress(text) {
			return nil, wrong
		}
	}
	return text, nil
}

// orWrong keeps errors that aren't about the value.
func orWrong(err, wrong error) error {
	var f failure
	if errors.As(err, &f) {
		return wrong
	}
	return err
}

// ask sends something to a program while someone waits, and returns its answer. There is no
// second try.
func (s *Service) ask(ctx context.Context, bot int64, what answer) (json.RawMessage, error) {
	body, err := json.Marshal(what)
	if err != nil {
		return nil, err
	}
	var address *string
	var secret string
	err = s.DB.QueryRow(ctx, "SELECT address, secret FROM slack_apps JOIN users USING (user_id) WHERE user_id = $1 AND users.active", bot).Scan(&address, &secret)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errDeaf
	}
	if err != nil {
		return nil, err
	}
	if address != nil {
		header := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
		res, err := s.send(ctx, *address, secret, []byte(url.Values{"payload": {string(body)}}.Encode()), header)
		if err != nil {
			return nil, errSilent
		}
		defer func() { _ = res.Body.Close() }()
		out, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
		if err != nil || res.StatusCode/100 != 2 {
			return nil, errSilent
		}
		return out, nil
	}
	var id int64
	err = s.DB.QueryRow(ctx, "INSERT INTO slack_asks(bot_id, body) SELECT user_id, $2 FROM slack_apps WHERE user_id = $1 RETURNING ask_id", bot, string(body)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errDeaf
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		// Also when whoever clicked has gone.
		short, cancel := context.WithTimeout(context.WithoutCancel(ctx), patience)
		defer cancel()
		if _, err := s.DB.Exec(short, "DELETE FROM slack_asks WHERE ask_id = $1", id); err != nil {
			slog.Error("a question to a program for Slack stays until it's cleaned up", "error", err)
		}
	}()
	look := time.NewTicker(50 * time.Millisecond)
	defer look.Stop()
	late := time.NewTimer(patience)
	defer late.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-late.C:
			return nil, errSilent
		case <-look.C:
		}
		var answered bool
		var out *string
		err := s.DB.QueryRow(ctx, "SELECT answered, answer::text FROM slack_asks WHERE ask_id = $1", id).Scan(&answered, &out)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errDeaf // its settings were removed
		}
		if err != nil {
			return nil, err
		}
		if answered {
			if out == nil {
				return nil, nil
			}
			return json.RawMessage(*out), nil
		}
	}
}

// answered is where a program answers a click later on. The address is the proof.
func (s *Service) answered(w http.ResponseWriter, r *http.Request) {
	c := &call{Service: s, w: w, r: r}
	refuse := func(status int, name string) { httpapi.JSON(w, status, answer{"ok": false, "error": name}) }
	if err := c.read(); err != nil {
		refuse(http.StatusBadRequest, c.known(err).name)
		return
	}
	hash := sha256.Sum256([]byte(r.PathValue("token")))
	var bot, message, person int64
	err := s.DB.QueryRow(r.Context(), `UPDATE slack_answers SET uses = uses + 1 WHERE answer_hash = $1 AND uses < $2 AND made_at > clock_timestamp() - interval '30 minutes'
		RETURNING bot_id, message_id, person`, hash[:], mostAnswers).Scan(&bot, &message, &person)
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(http.StatusNotFound, "expired_url")
		return
	}
	if err == nil {
		err = s.reply(r.Context(), c, bot, message, person)
	}
	if err != nil {
		f := c.known(err)
		status := http.StatusBadRequest
		if f.name == "internal_error" {
			status = http.StatusInternalServerError
		}
		refuse(status, f.name)
		return
	}
	httpapi.JSON(w, http.StatusOK, answer{"ok": true})
}

func (s *Service) reply(ctx context.Context, in *call, bot, message, person int64) error {
	c, err := s.as(ctx, bot)
	if err != nil {
		return err
	}
	if c == nil {
		return fail("account_inactive")
	}
	c.args = in.args
	var sent time.Time
	var channel, conversation *int64
	if err := s.DB.QueryRow(ctx, "SELECT sent_at, channel_id, conversation_id FROM messages WHERE message_id = $1", message).Scan(&sent, &channel, &conversation); err != nil {
		return err
	}
	p, err := c.holds(channel, conversation)
	if err != nil {
		return err
	}
	c.args["channel"], c.args["ts"] = p.id(), TS(sent, message)
	switch {
	case c.on("delete_original"):
		_, err = deleteMessage(c)
	case c.on("replace_original"):
		_, err = updateMessage(c)
	case c.args["response_type"] == "in_channel":
		_, err = methods["chat.postMessage"](c)
	default:
		_, err = c.note(person)
	}
	return err
}

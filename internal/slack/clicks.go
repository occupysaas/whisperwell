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
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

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
	mostClicks    = 3 // of one person that wait for a program, at this server
)

var (
	errDeaf   = httpapi.Fail(http.StatusConflict, "The program of this bot isn't set up to get answers.")
	errSilent = httpapi.Fail(http.StatusGatewayTimeout, "The program of this bot didn't answer.")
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
		return httpapi.Fail(http.StatusTooManyRequests, "Wait until the program answers.")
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
	var parts []messages.Part
	if err := json.Unmarshal([]byte(raw), &parts); err != nil {
		return err
	}
	who := &call{Service: s, w: nowhere{}, r: r, user: u, args: map[string]string{}}
	control := find(parts, in.Block, in.Action)
	if control == nil {
		return errNoPart
	}
	action, err := who.chose(*control, in.Values)
	if err != nil {
		return err
	}
	now := time.Now()
	action["block_id"], action["action_id"], action["action_ts"] = control.Block, control.Action, fmt.Sprintf("%d.%06d", now.Unix(), now.Nanosecond()/1000)
	state := map[string]answer{}
	note := func(c *messages.Control, values []string) error {
		if c == nil || c.Kind == "button" || c.Kind == "overflow" {
			return nil
		}
		value, err := who.chose(*c, values)
		if err != nil {
			return err
		}
		if state[c.Block] == nil {
			state[c.Block] = answer{}
		}
		state[c.Block][c.Action] = value
		return nil
	}
	for _, p := range parts { // what was chosen from the start
		for _, c := range p.Controls {
			if note(&c, c.Chosen) != nil { // perhaps of someone who isn't there any more
				_ = note(&c, nil)
			}
		}
	}
	for _, one := range in.State {
		if err := note(find(parts, one.Block, one.Action), one.Values); err != nil {
			return err
		}
	}
	if err := note(control, in.Values); err != nil {
		return err
	}

	program, err := s.as(ctx, bot)
	if err != nil {
		return err
	}
	if program == nil {
		return errDeaf
	}
	kind, number := Channel, channel
	if channel == nil {
		kind, number = Direct, conversation
	}
	p, err := program.placeAt(kind, *number)
	if kind == Direct && errors.Is(err, fail("channel_not_found")) {
		p, err = program.placeAt(Group, *number)
	}
	var gone failure
	if errors.As(err, &gone) {
		return errDeaf // it was removed from the channel
	}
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
	_, err = s.ask(ctx, bot, answer{"type": "block_actions", "team": answer{"id": teamID, "domain": "whisperwell"},
		"user":       answer{"id": ID(Person, u.ID), "username": handle(u.DisplayName), "name": handle(u.DisplayName), "team_id": teamID},
		"api_app_id": ID(App, bot), "token": "", "enterprise": nil, "is_enterprise_install": false,
		"container": answer{"type": "message", "message_ts": m["ts"], "channel_id": p.id(), "is_ephemeral": false},
		"channel":   place, "message": m, "state": answer{"values": state}, "actions": []answer{action},
		"response_url": program.site() + answerAddress + token})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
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
func (c *call) chose(from messages.Control, values []string) (answer, error) {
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
	err = s.DB.QueryRow(ctx, "SELECT address, secret FROM slack_apps WHERE user_id = $1", bot).Scan(&address, &secret)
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
	var bot, message int64
	err := s.DB.QueryRow(r.Context(), `UPDATE slack_answers SET uses = uses + 1 WHERE answer_hash = $1 AND uses < $2 AND made_at > clock_timestamp() - interval '30 minutes'
		RETURNING bot_id, message_id`, hash[:], mostAnswers).Scan(&bot, &message)
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(http.StatusNotFound, "expired_url")
		return
	}
	if err == nil {
		err = s.reply(r.Context(), c, bot, message)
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

func (s *Service) reply(ctx context.Context, in *call, bot, message int64) error {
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
	kind, number := Channel, channel
	if channel == nil {
		kind, number = Direct, conversation
	}
	p, err := c.placeAt(kind, *number)
	if kind == Direct && errors.Is(err, fail("channel_not_found")) {
		p, err = c.placeAt(Group, *number)
	}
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
		err = fail("unsupported_response_type") // for one person
	}
	return err
}

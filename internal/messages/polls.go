// Adapted from Zulip: zerver/lib/widget.py, zerver/views/submessage.py,
// zerver/actions/submessage.py and zerver/lib/validator.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: Go and
// PostgreSQL. Only polls, votes only for options that exist, and limits for what is added.

package messages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const (
	maxOptionNumber = 1000 // as in Zulip
	maxAdded        = 200  // options that people add to one poll
	maxPollText     = 1000 // characters of an added option or a new question
)

// submessage is a poll, or a change to it, as programs get it.
type submessage struct {
	ID      int64  `json:"id"`
	Message int64  `json:"message_id"`
	Sender  int64  `json:"sender_id"`
	Kind    string `json:"msg_type"`
	Content string `json:"content"`
}

// poll is the one that a message starts.
type poll struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

var listMark = regexp.MustCompile(`^[-*]?\s*`)

func isLineEnd(r rune) bool {
	return strings.ContainsRune("\n\r\v\f\x1c\x1d\x1e\u0085\u2028\u2029", r)
}

// readPoll reads a message that starts with /poll. The question is on the same line,
// and each other line is an option.
func readPoll(text string) *poll {
	rest, ok := strings.CutPrefix(text, "/poll")
	if first, _ := utf8.DecodeRuneInString(rest); !ok || rest != "" && !unicode.IsSpace(first) {
		return nil
	}
	question := rest
	if end := strings.IndexFunc(rest, isLineEnd); end >= 0 {
		question, rest = rest[:end], rest[end:]
	} else {
		rest = ""
	}
	p := &poll{Question: strings.TrimSpace(question), Options: []string{}}
	for line := range strings.FieldsFuncSeq(rest, isLineEnd) {
		line = strings.TrimSpace(line)
		if line = line[len(listMark.FindString(line)):]; line != "" {
			p.Options = append(p.Options, line)
		}
	}
	return p
}

// quote writes text as JSON, with < and > as they are.
func quote(text string) (string, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(text)
	return strings.TrimSuffix(b.String(), "\n"), err
}

// start is the first submessage of a poll, with the spaces that Python writes.
func (p *poll) start() (string, error) {
	question, err := quote(p.Question)
	if err != nil {
		return "", err
	}
	options := make([]string, len(p.Options))
	for i, option := range p.Options {
		if options[i], err = quote(option); err != nil {
			return "", err
		}
	}
	return `{"widget_type": "poll", "extra_data": {"question": ` + question + `, "options": [` + strings.Join(options, ", ") + `]}}`, nil
}

// savePoll saves the poll that a new message starts, if it does.
func (m *message) savePoll(ctx context.Context, tx pgx.Tx) error {
	p := readPoll(m.content)
	if p == nil {
		return nil
	}
	if len(p.Options) > maxOptionNumber+1 {
		return zulipapi.Fail(fmt.Sprintf("A poll can have %d options.", maxOptionNumber+1))
	}
	content, err := p.start()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO submessages(message_id, sender_id, kind, key, content) VALUES ($1, $2, 'poll', '', $3)", m.id, m.sender, content)
	return err
}

func loadPolls(ctx context.Context, tx pgx.Tx, ids []int64, posts []post) error {
	byID := make(map[int64]*post, len(posts))
	for i := range posts {
		posts[i].submessages = []submessage{}
		byID[posts[i].id] = &posts[i]
	}
	rows, err := tx.Query(ctx, `SELECT submessage_id, message_id, sender_id, content FROM submessages
		WHERE message_id = ANY($1) ORDER BY submessage_id`, ids)
	if err != nil {
		return err
	}
	one := submessage{Kind: "widget"}
	_, err = pgx.ForEachRow(rows, []any{&one.ID, &one.Message, &one.Sender, &one.Content}, func() error {
		p := byID[one.Message]
		p.submessages = append(p.submessages, one)
		return nil
	})
	return err
}

// pollChange is what someone does with a poll.
type pollChange struct {
	kind, key, text string
	vote, number    int
}

// readPollChange checks the JSON that a program sends.
func readPollChange(content string) (c pollChange, err error) {
	if !json.Valid([]byte(content)) {
		return c, zulipapi.Fail("Invalid json for submessage")
	}
	var in map[string]json.RawMessage
	if json.Unmarshal([]byte(content), &in) != nil || in == nil {
		return c, zulipapi.Fail("poll data is not a dict")
	}
	read := func(name, kind string, to any) error {
		raw, ok := in[name]
		if !ok {
			return zulipapi.Fail(name + " key is missing from poll data")
		}
		delete(in, name)
		if string(raw) == "null" || json.Unmarshal(raw, to) != nil {
			return zulipapi.Fail(fmt.Sprintf(`poll data["%s"] is not %s`, name, kind))
		}
		return nil
	}
	if err = read("type", "a string", &c.kind); err != nil {
		return c, err
	}
	switch c.kind {
	case "vote":
		if err = read("key", "a string", &c.key); err == nil {
			err = read("vote", "an integer", &c.vote)
		}
		if err == nil && c.vote != 1 && c.vote != -1 {
			err = zulipapi.Fail(`Invalid poll data["vote"]`)
		}
	case "question":
		err = read("question", "a string", &c.text)
	case "new_option":
		if err = read("option", "a string", &c.text); err == nil {
			err = read("idx", "an integer", &c.number)
		}
		if err == nil && c.number < 0 {
			err = zulipapi.Fail(`poll data["idx"] is too small`)
		}
		if err == nil && c.number > maxOptionNumber {
			err = zulipapi.Fail(`poll data["idx"] is too large`)
		}
	default:
		return c, zulipapi.Fail("Unknown type for poll data: " + c.kind)
	}
	if err != nil {
		return c, err
	}
	if len(in) > 0 {
		names := make([]string, 0, len(in))
		for name := range in {
			names = append(names, name)
		}
		return c, zulipapi.Fail("Unexpected arguments: " + strings.Join(names, ", "))
	}
	if c.kind != "vote" && strings.TrimSpace(c.text) == "" {
		return c, zulipapi.Fail("A question or an option can't be empty.")
	}
	if utf8.RuneCountInString(c.text) > maxPollText {
		return c, zulipapi.Fail(fmt.Sprintf("A question or an option can have %d characters.", maxPollText))
	}
	if strings.ContainsRune(c.text+c.key, 0) {
		return c, zulipapi.Fail("Message must not contain null bytes")
	}
	return c, nil
}

// json is what is saved and sent: what was checked, and nothing else that was in the request.
func (c pollChange) json() (string, error) {
	text := c.text
	if c.kind == "vote" {
		text = c.key
	}
	text, err := quote(text)
	switch c.kind {
	case "vote":
		return fmt.Sprintf(`{"type":"vote","key":%s,"vote":%d}`, text, c.vote), err
	case "new_option":
		return fmt.Sprintf(`{"type":"new_option","option":%s,"idx":%d}`, text, c.number), err
	}
	return `{"type":"question","question":` + text + `}`, err
}

func (s *Service) changePoll(c *zulipapi.Call) (any, error) {
	var in struct {
		Message int64  `json:"message_id"`
		Kind    string `json:"msg_type"`
		Content string `json:"content"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx, user := c.Request.Context(), c.User.ID
	return nil, s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
		if err := lockMessage(ctx, tx, c, in.Message, false); err != nil {
			return err
		}
		var author int64
		var start string
		err := tx.QueryRow(ctx, "SELECT sender_id, content FROM submessages WHERE message_id = $1 AND kind = 'poll'", in.Message).Scan(&author, &start)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && in.Kind != "widget" {
			return zulipapi.Fail("You cannot attach a submessage to this message.")
		}
		if err != nil {
			return err
		}
		change, err := readPollChange(in.Content)
		if err != nil {
			return err
		}
		if change.kind == "question" && author != user {
			return zulipapi.Fail("You can't edit a question unless you are the author.")
		}
		if change.kind != "question" {
			options, added, err := pollOptions(ctx, tx, in.Message, start)
			if err != nil {
				return err
			}
			if change.kind == "vote" {
				if _, ok := options[change.key]; !ok {
					return zulipapi.Fail("This poll doesn't have that option.")
				}
			} else {
				change.key = fmt.Sprintf("%d,%d", user, change.number)
				if _, ok := options[change.key]; ok {
					return zulipapi.Fail("You already added an option with this number.")
				}
				for _, text := range options {
					if text == change.text {
						return zulipapi.Fail("This poll already has that option.")
					}
				}
				if added >= maxAdded {
					return zulipapi.Fail("This poll has too many options.")
				}
			}
		}
		content, err := change.json()
		if err != nil {
			return err
		}
		// Only the last vote counts, so the ones before needn't stay.
		if _, err := tx.Exec(ctx, "DELETE FROM submessages WHERE message_id = $1 AND kind = $2 AND key = $3 AND sender_id = $4", in.Message, change.kind, change.key, user); err != nil {
			return err
		}
		one := submessage{Message: in.Message, Sender: user, Kind: "widget", Content: content}
		if err := tx.QueryRow(ctx, "INSERT INTO submessages(message_id, sender_id, kind, key, content) VALUES ($1, $2, $3, $4, $5) RETURNING submessage_id",
			in.Message, user, change.kind, change.key, content).Scan(&one.ID); err != nil {
			return err
		}
		note, err := json.Marshal(one)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO events(kind, object_id, note, people) VALUES ('submessage', $1, $2, ARRAY(SELECT audience($1)))", in.Message, string(note))
		return err
	})
}

// pollOptions are the texts of a poll's options by key, and how many people added. Of
// several with the same text only the first counts, as programs show no other.
func pollOptions(ctx context.Context, tx pgx.Tx, id int64, start string) (options map[string]string, added int, err error) {
	var first struct {
		Data poll `json:"extra_data"`
	}
	if err := json.Unmarshal([]byte(start), &first); err != nil {
		return nil, 0, err
	}
	options = map[string]string{}
	known := map[string]bool{}
	for i, text := range first.Data.Options {
		if !known[text] {
			known[text] = true
			options[fmt.Sprintf("canned,%d", i)] = text
		}
	}
	rows, err := tx.Query(ctx, "SELECT key, content FROM submessages WHERE message_id = $1 AND kind = 'new_option'", id)
	if err != nil {
		return nil, 0, err
	}
	var key, content string
	_, err = pgx.ForEachRow(rows, []any{&key, &content}, func() error {
		var one struct {
			Option string `json:"option"`
		}
		added++
		err := json.Unmarshal([]byte(content), &one)
		options[key] = one.Option
		return err
	})
	return options, added, err
}

func readPollEvent(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
	ids, err := access.Readable(ctx, tx, to.ID, []int64{c.Object})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var one submessage
	if err := json.Unmarshal([]byte(c.Note), &one); err != nil {
		return nil, err
	}
	return []map[string]any{{"msg_type": one.Kind, "message_id": one.Message, "submessage_id": one.ID, "sender_id": one.Sender, "content": one.Content}}, nil
}

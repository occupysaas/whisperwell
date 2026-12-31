// Package demo fills an empty server with made-up people and conversations, for
// people who want to try the app and for the pictures in the README.
package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
)

// People are who can sign in afterwards, all with the same password. The first is an owner.
var People = []auth.User{
	{Email: "ada@example.com", DisplayName: "Ada Bello", Role: auth.Owner},
	{Email: "mei@example.com", DisplayName: "Mei Tanaka"},
	{Email: "noam@example.com", DisplayName: "Noam Levy"},
	{Email: "rosa@example.com", DisplayName: "Rosa Marín"},
	{Email: "omar@example.com", DisplayName: "Omar Diaz"},
	{Email: "ines@example.com", DisplayName: "Ines Prado"},
}

var channels = [][2]string{
	{"design", "How it looks and feels"},
	{"engineering", "Building and running it"},
	{"kitchen", "Lunch, plants and birthdays"},
	{"support", "Questions from customers"},
}

type message struct {
	from string
	// to is a channel, or first names with commas.
	to, topic, text string
	// likes are who reacts, and how.
	likes map[string]string
}

var messages = []message{
	{"omar", "kitchen", "Friday lunch", "/poll Noodles or dumplings on Friday?\n- Noodles\n- Dumplings", nil},
	{"rosa", "kitchen", "Friday lunch", "Dumplings :heart:", nil},
	{"ines", "support", "Export takes too long", "A customer with 40,000 rows waits about a minute. Is that expected?", nil},
	{"noam", "support", "Export takes too long", "No. I can look at it this afternoon.", nil},
	{"omar", "engineering", "Release 2.4", "All checks pass. I’ll tag it after lunch.", nil},
	{"noam", "engineering", "Release 2.4", "The migration takes 3 seconds on a copy of our data:\n```sql\nALTER TABLE orders ADD COLUMN shipped_at timestamptz;\n```", nil},
	{"mei", "engineering", "Flaky upload test", "It failed again tonight. The test waits for a fixed time, so I’m changing it to wait for the event.", nil},
	{"mei", "design", "New onboarding", "I tried the first three screens with five people. **What I saw:**\n\n1. Everyone found *Create a project* at once\n2. Three of five skipped the tour\n3. Nobody noticed the link to import", nil},
	{"rosa", "design", "New onboarding", "Then let’s drop the tour, and put the import where they look first.", nil},
	{"noam", "design", "New onboarding", "> Nobody noticed the link to import\n\nWe could offer it on the empty project page:\n\n| Page | Before | After |\n|---|---|---|\n| Welcome | Tour | Create a project |\n| Empty project | Nothing | Import or start |", map[string]string{"ada": "thumbs_up", "rosa": "thumbs_up"}},
	{"mei", "design", "New onboarding", "I like it. @**Ada Bello** can you check the wording? The plan is in #**engineering>Release 2.4**.", map[string]string{"omar": "tada"}},
	{"rosa", "ada", "", "Do you have ten minutes before the review?", nil},
	{"mei", "ada,noam", "", "I moved our call to 15:00.", nil},
}

// Fill adds everything through the server's own API, so that it is as real as what
// people write. It refuses a database that somebody uses.
func Fill(ctx context.Context, db *pgxpool.Pool, server http.Handler, password string) error {
	var used bool
	if err := db.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE server_bot IS NULL) OR EXISTS (SELECT FROM messages)").Scan(&used); err != nil {
		return err
	}
	if used {
		return errors.New("this server has accounts already. The demo only fills an empty database")
	}
	visitors := map[string]*visitor{}
	ids := map[string]int64{}
	var all []int64
	for _, p := range People {
		id, err := auth.AddUser(ctx, db, p, password)
		if err != nil {
			return err
		}
		first, _, _ := strings.Cut(p.Email, "@")
		v := &visitor{ctx: ctx, server: server}
		if _, err := v.ask("/whisperwell/1/session", map[string]string{"email": p.Email, "password": password}); err != nil {
			return err
		}
		visitors[first], ids[first], all = v, id, append(all, id)
	}
	places := map[string]int64{}
	for _, c := range channels {
		id, err := visitors["ada"].ask("/json/channels/create", url.Values{"name": {c[0]}, "description": {c[1]}, "subscribers": {asJSON(all)}})
		if err != nil {
			return err
		}
		places[c[0]] = id
	}
	for _, m := range messages {
		form := url.Values{"content": {m.text}}
		if channel, ok := places[m.to]; ok {
			form["type"], form["to"], form["topic"] = []string{"channel"}, []string{fmt.Sprint(channel)}, []string{m.topic}
		} else {
			var to []int64
			for _, first := range strings.Split(m.to, ",") {
				to = append(to, ids[first])
			}
			form["type"], form["to"] = []string{"direct"}, []string{asJSON(to)}
		}
		id, err := visitors[m.from].ask("/json/messages", form)
		if err != nil {
			return err
		}
		for who, emoji := range m.likes {
			if _, err := visitors[who].ask(fmt.Sprintf("/json/messages/%d/reactions", id), url.Values{"emoji_name": {emoji}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// visitor is one person's browser, without a network.
type visitor struct {
	ctx     context.Context
	server  http.Handler
	cookies []*http.Cookie
}

// ask sends a form, or an object as JSON, and returns the ID in the answer if it has one.
func (v *visitor) ask(path string, body any) (int64, error) {
	kind, data := "application/x-www-form-urlencoded", ""
	if form, ok := body.(url.Values); ok {
		data = form.Encode()
	} else {
		kind, data = "application/json", asJSON(body)
	}
	r := httptest.NewRequestWithContext(v.ctx, "POST", path, bytes.NewBufferString(data))
	r.Header.Set("Content-Type", kind)
	for _, c := range v.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	v.server.ServeHTTP(w, r)
	if w.Code >= 300 {
		return 0, fmt.Errorf("%s: %d %s", path, w.Code, strings.TrimSpace(w.Body.String()))
	}
	v.cookies = append(v.cookies, w.Result().Cookies()...)
	var answer struct {
		ID int64 `json:"id"`
	}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
			return 0, fmt.Errorf("%s: %w", path, err)
		}
	}
	return answer.ID, nil
}

func asJSON(value any) string {
	data, _ := json.Marshal(value) // numbers and strings, which always work
	return string(data)
}

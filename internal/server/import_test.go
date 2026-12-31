package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/imports"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

const zulipExport = "../imports/testdata/zulip-13.5"

type shape = map[string]any

// list is the objects under a name in an answer.
func list(from shape, name string) (all []shape) {
	some, _ := from[name].([]any)
	for _, one := range some {
		all = append(all, one.(shape))
	}
	return all
}

func pick(from shape, names ...string) shape {
	to := shape{}
	for _, name := range names {
		if value, ok := from[name]; ok {
			to[name] = value
		}
	}
	return to
}

// sorted orders a list by its text, as the order isn't part of what is compared.
func sorted(all []any) []any {
	if all == nil {
		return []any{}
	}
	slices.SortFunc(all, func(a, b any) int { return less(a, b) })
	return all
}

func less(a, b any) int {
	x, _ := a.(float64)
	y, ok := b.(float64)
	if ok {
		return int(x - y)
	}
	if c, ok := a.([]any); ok && len(c) > 0 {
		for i, one := range c {
			if order := less(one, b.([]any)[i]); order != 0 {
				return order
			}
		}
		return 0
	}
	if fmt.Sprint(a) < fmt.Sprint(b) {
		return -1
	}
	return 1
}

// What Zulip has and we don't: a summary by an AI, billing, and channels that the internet can read.
var notHere = []string{"realm_can_summarize_topics_group", "realm_can_manage_billing_group", "realm_can_create_web_public_channel_group"}

// samePage takes out of the HTML where we differ on purpose: the addresses of emoji and
// previews, the numbers of groups, and formulas, which the browser draws here.
func samePage(page any) string {
	text, _ := page.(string)
	text, _, _ = strings.Cut(text, `<span class="katex">`)
	text = regexp.MustCompile(`data-user-group-id="\d+"`).ReplaceAllString(text, "a group")
	return strings.ReplaceAll(regexp.MustCompile(`/user_avatars/\d+/emoji/images/(1-)?`).ReplaceAllString(text, "emoji/"), ".jpg", ".webp")
}

// What everyone gets from a Zulip server is what they get here after the import. The
// answers were recorded from Zulip 13.5, with made-up people.
func TestImportFromZulip(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	stored := &files.Service{DB: db}
	one := imports.Import{DB: db, Files: stored, Folder: zulipExport, Out: io.Discard,
		Password: func(address string) (string, error) {
			equal(t, "the first owner", address, "ada@example.com")
			return password, nil
		}}
	if err := one.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{App: fstest.MapFS{}, DB: db, Live: runLive(t, db), Files: stored})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s := &site{t: t, url: srv.URL, db: db}
	equal(t, "people with a password", s.count("SELECT count(*) FROM users WHERE password_hash <> ''"), 1)
	s.exec("UPDATE users SET password_hash = (SELECT password_hash FROM users WHERE password_hash <> '') WHERE active AND bot_type IS NULL")

	var want map[string]shape
	readJSON(t, zulipExport+".answers.json", &want)
	for name, theirs := range want {
		email := map[string]string{"Ada": "ada", "Ines": "ines", "Mei": "mei", "Noam": "noam", "Gus": "gus"}[name] + "@example.com"
		ours := asInTheRecording(t, s.signIn(email), theirs)
		for _, own := range notHere {
			delete(theirs["permissions"].(shape), own)
		}
		for part, value := range theirs {
			compare(t, name+"."+part, ours[part], value)
		}
	}
}

func compare(t *testing.T, at string, got, want any) {
	t.Helper()
	switch w := want.(type) {
	case shape:
		if g, ok := got.(shape); ok {
			for name := range w {
				compare(t, at+"."+name, g[name], w[name])
			}
			return
		}
	case []any:
		if g, ok := got.([]any); ok && len(g) == len(w) {
			for i := range w {
				compare(t, at+"["+strconv.Itoa(i)+"]", g[i], w[i])
			}
			return
		}
	}
	switch {
	case strings.HasSuffix(at, ".html"):
		got, want = samePage(got), samePage(want)
	case strings.HasSuffix(at, ".content_html_diff"):
		return // ours compares only the texts
	}
	if !reflect.DeepEqual(got, want) {
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		t.Errorf("%s\n got %s\nwant %s", at, a, b)
	}
}

func asInTheRecording(t *testing.T, c *client, theirs shape) shape {
	t.Helper()
	const all = "narrow=%5B%5D&num_before=1000&num_after=0&anchor=newest&allow_empty_topic_name=true&apply_markdown="
	plain := c.zulip(200, "GET", "/messages?"+all+"false", "").body.(shape)
	pages := map[any]any{}
	for _, m := range list(c.zulip(200, "GET", "/messages?"+all+"true", "").body.(shape), "messages") {
		pages[m["id"]] = m["content"]
	}
	state := c.zulip(200, "POST", "/register", form("event_types", "[]", "include_subscribers", "true", "fetch_event_types",
		`["message","subscription","realm_user","realm_user_groups","user_topic","muted_users","alert_words","user_status","update_message_flags","custom_profile_fields","realm","user_settings","realm_emoji","realm_linkifiers","starred_messages"]`,
		"client_capabilities", `{"notification_settings_null":true,"bulk_message_deletion":true,"user_avatar_url_field_optional":false,"user_settings_object":true,"linkifier_url_template":true,"include_deactivated_groups":true,"archived_channels":true,"empty_topic_name":true}`)).body.(shape)

	names := map[any]any{}
	for _, g := range list(state, "realm_user_groups") {
		names[g["id"]] = g["name"]
	}
	group := func(value any) any {
		if o, ok := value.(shape); ok {
			inside := []any{}
			for _, id := range o["direct_subgroups"].([]any) {
				inside = append(inside, names[id])
			}
			return shape{"people": sorted(o["direct_members"].([]any)), "groups": sorted(inside)}
		}
		return names[value]
	}
	groupsIn := func(from, to shape, prefix string) shape {
		for name, value := range from {
			if len(name) > len(prefix) && name[:len(prefix)] == prefix {
				to[name] = group(value)
			}
		}
		return to
	}

	messages, public, history := []any{}, []any{}, shape{}
	for _, m := range list(plain, "messages") {
		one := pick(m, "id", "sender_id", "type", "subject", "content", "flags", "timestamp", "client")
		one["html"], one["stream"], one["to"], one["edited"] = pages[m["id"]], m["stream_id"], nil, m["last_edit_timestamp"]
		if m["type"] == "private" {
			to := []any{}
			for _, p := range list(m, "display_recipient") {
				to = append(to, p["id"])
			}
			one["to"] = sorted(to)
		}
		reactions, polls := []any{}, []any{}
		for _, r := range list(m, "reactions") {
			reactions = append(reactions, []any{r["user_id"], r["emoji_name"], r["emoji_code"], r["reaction_type"]})
		}
		for _, r := range list(m, "submessages") {
			var content any
			if err := json.Unmarshal([]byte(r["content"].(string)), &content); err != nil {
				t.Fatal(err)
			}
			polls = append(polls, []any{r["sender_id"], content})
		}
		one["reactions"], one["submessages"] = reactions, polls
		messages = append(messages, one)
		id := fmt.Sprint(m["id"])
		if theirs["history"].(shape)[id] != nil {
			history[id] = c.zulip(200, "GET", "/messages/"+id+"/history?allow_empty_topic_name=true", "").at("message_history")
		}
	}
	for _, m := range list(c.zulip(200, "GET", "/messages?num_before=1000&num_after=0&anchor=newest&narrow=%5B%7B%22operator%22%3A%22channels%22%2C%22operand%22%3A%22public%22%7D%5D", "").body.(shape), "messages") {
		public = append(public, m["id"])
	}
	noted := state["unread_msgs"].(shape)
	channels, direct := []any{}, []any{}
	for _, one := range list(noted, "streams") {
		channels = append(channels, []any{one["stream_id"], one["topic"], one["unread_message_ids"]})
	}
	for _, kind := range []string{"pms", "huddles"} {
		for _, one := range list(noted, kind) {
			direct = append(direct, one["unread_message_ids"].([]any)...)
		}
	}
	places := shape{}
	for _, kind := range []string{"subscriptions", "unsubscribed", "never_subscribed"} {
		of := []any{}
		for _, one := range list(state, kind) {
			o := groupsIn(one, pick(one, "stream_id", "name", "description", "invite_only", "history_public_to_subscribers", "is_archived", "color", "is_muted",
				"pin_to_top", "folder_id", "topics_policy", "creator_id", "desktop_notifications", "wildcard_mentions_notify"), "can_")
			people, _ := one["subscribers"].([]any)
			o["subscribers"] = sorted(people)
			of = append(of, o)
		}
		slices.SortFunc(of, func(a, b any) int { return less(a.(shape)["stream_id"], b.(shape)["stream_id"]) })
		places[kind] = of
	}
	groups := []any{}
	for _, g := range list(state, "realm_user_groups") {
		if g["is_system_group"] == true {
			continue
		}
		inside := []any{}
		for _, id := range g["direct_subgroup_ids"].([]any) {
			inside = append(inside, names[id])
		}
		groups = append(groups, groupsIn(g, shape{"name": g["name"], "description": g["description"], "people": sorted(g["members"].([]any)), "inside": sorted(inside)}, "can_"))
	}
	slices.SortFunc(groups, func(a, b any) int { return less(a.(shape)["name"], b.(shape)["name"]) })
	rows := func(kind string, names ...string) []any {
		of := []any{}
		for _, one := range list(state, kind) {
			row := []any{}
			for _, name := range names {
				row = append(row, one[name])
			}
			of = append(of, row)
		}
		return of
	}
	muted := []any{}
	for _, one := range list(state, "muted_users") {
		muted = append(muted, one["id"])
	}
	people := []any{}
	for _, u := range list(state, "realm_users") {
		said := shape{}
		if data, ok := u["profile_data"].(shape); ok {
			for id, value := range data {
				said[id] = value.(shape)["value"]
			}
		}
		people = append(people, []any{u["user_id"], u["full_name"], u["role"], u["is_bot"], said})
	}
	emoji := []any{}
	for _, one := range state["realm_emoji"].(shape) {
		e := one.(shape)
		emoji = append(emoji, []any{e["id"], e["name"], e["author_id"], e["deactivated"]})
	}
	permissions := groupsIn(state, shape{}, "realm_can_")
	for _, name := range []string{"realm_create_multiuse_invite_group", "realm_direct_message_initiator_group", "realm_direct_message_permission_group"} {
		permissions[name] = group(state[name])
	}
	return shape{
		"id": state["user_id"], "messages": messages, "public": public, "history": history,
		"unread":  shape{"channels": sorted(channels), "mentions": sorted(noted["mentions"].([]any)), "direct": sorted(direct)},
		"starred": sorted(state["starred_messages"].([]any)), "channels": places, "groups": groups,
		"topics": sorted(slices.DeleteFunc(rows("user_topics", "stream_id", "topic_name", "visibility_policy"), func(row any) bool {
			return row.([]any)[0] == float64(10) // archived: Zulip leaves those out
		})), "muted": sorted(muted),
		"words": sorted(state["alert_words"].([]any)), "statuses": state["user_status"], "settings": state["user_settings"],
		"people": sorted(people), "fields": rows("custom_profile_fields", "id", "name", "type", "hint", "field_data", "order"),
		"permissions": permissions, "limits": state, "linkifiers": rows("realm_linkifiers", "pattern", "url_template"), "emoji": sorted(emoji),
	}
}

// Adapted from Zulip: zerver/webhooks/jira/view.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Gidora's events too, comments as documents, and
// nothing about what only some people can read.

package webhooks

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/notices"
)

// jiraEvent is a request from Jira or Gidora about to become a message.
type jiraEvent struct {
	p      value
	gidora bool
	fields []string                          // the changes worth a message. None are all
	person func(u value) (string, error)     // a mention, or empty
	named  func(name string) (string, error) // the same for a name in a text
}

// jiraSilent are events that say little, as in Zulip.
var jiraSilent = []string{"attachment_created", "issuelink_created", "issuelink_deleted", "jira:version_released", "jira:worklog_updated",
	"sprint_closed", "sprint_started", "worklog_created", "worklog_updated"}

// gidoraSilent begin the names of events that have no message from Gidora.
var gidoraSilent = []string{"attachment_", "worklog_", "project_", "sprint_", "issue_property_"}

func (s *Service) jira(r *http.Request, _ url.Values, p value) (report, error) {
	return s.issues(r, jiraEvent{p: p}, func(event string) bool { return slices.Contains(jiraSilent, event) })
}

func (s *Service) gidora(r *http.Request, query url.Values, p value) (report, error) {
	e := jiraEvent{p: p, gidora: true}
	if !query.Has("only_events") {
		e.fields = []string{"status", "assignee", "summary", "priority", "duedate"}
	}
	said, err := s.issues(r, e, func(event string) bool {
		return slices.ContainsFunc(gidoraSilent, func(start string) bool { return strings.HasPrefix(event, start) }) && event != "sprint_started" && event != "sprint_closed"
	})
	said.quiet = said.event == "comment_updated" || said.event == "comment_deleted"
	return said, err
}

func (s *Service) issues(r *http.Request, e jiraEvent, silent func(event string) bool) (said report, err error) {
	defer shaped(&err)
	event := e.p.at("webhookEvent").text()
	if silent(event) {
		return report{}, nil
	}
	e.person = func(u value) (string, error) { return s.jiraPerson(r.Context(), u) }
	e.named = func(name string) (string, error) {
		return s.onePerson(r.Context(), "lower(display_name) = lower($1)", name)
	}
	said, err = e.report(event)
	said.delivery = r.Header.Get("X-Atlassian-Webhook-Identifier")
	if !regexp.MustCompile(`^[\x21-\x7e]{1,200}$`).MatchString(said.delivery) {
		said.delivery = ""
	}
	return said, err
}

// jiraPerson finds the person here by their account ID, which they have in their profile, or
// by their address, if the other side sends it.
func (s *Service) jiraPerson(ctx context.Context, u value) (string, error) {
	if id := u.at("accountId").textOr(""); id != "" {
		if found, err := s.named(ctx, "atlassian", id); err != nil || found != "" {
			return found, err
		}
	}
	if email := u.at("emailAddress").textOr(""); email != "" {
		return s.onePerson(ctx, "email = lower($1)", email)
	}
	return "", nil
}

func (s *Service) onePerson(ctx context.Context, where, text string) (string, error) {
	rows, err := s.People.DB.Query(ctx, "SELECT user_id, display_name FROM users WHERE active AND bot_type IS NULL AND server_bot IS NULL AND "+where+" LIMIT 2", text)
	if err != nil {
		return "", err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[notices.Person])
	if err != nil || len(found) != 1 {
		return "", err
	}
	return markup.Person(found[0].ID, found[0].Name), nil
}

func (e jiraEvent) report(event string) (said report, err error) {
	said.event = event
	switch event {
	case "gidora:test":
		if !e.gidora {
			return said, errUnknownEvent(event)
		}
		// Without a name of an event, so that only_events doesn't leave it out.
		said.event, said.topic, said.text = "", "Gidora", "Gidora can send messages here."
		return said, nil
	case "sprint_started", "sprint_closed":
		sprint := e.p.at("sprint")
		name, did := oneLine(sprint.at("name").say()), "started"
		if event == "sprint_closed" {
			did = "completed"
		}
		who, err := e.who(e.p.at("user"))
		if err != nil {
			return said, err
		}
		said.topic, said.text, said.record = name, who+" "+did+" the sprint **"+name+"**.", "sprint "+sprint.at("self").textOr(name)
		if goal := sprint.at("goal").textOr(""); goal != "" && did == "started" {
			said.text += "\n" + quoted(goal)
		}
		return said, nil
	case "jira:issue_created", "jira:issue_deleted", "jira:issue_updated", "comment_created", "comment_updated", "comment_deleted":
	default:
		return said, errUnknownEvent(event)
	}
	if e.hidden() {
		return report{}, nil
	}
	key, title := e.issue()
	said.topic, said.record = key+": "+title, key
	if issue := e.p.at("issue"); issue.any != nil {
		// Two servers can have the same key. Versions of the API have other addresses for one issue.
		if base := beforeAPI.FindStringSubmatch(issue.at("self").textOr("")); base != nil {
			id := issue.at("id")
			said.record = base[1] + " " + key
			if id.some() {
				said.record = base[1] + " " + fmt.Sprint(id.any) // a text or a number
			}
		}
	}
	said.text, err = e.text(event)
	return said, err
}

// hidden is what only some people can read there. In a channel far more could.
func (e jiraEvent) hidden() bool {
	if comment := e.p.at("comment"); comment.any != nil && (comment.at("visibility").some() || comment.at("jsdPublic").any == false) {
		return true
	}
	if issue := e.p.at("issue"); issue.any != nil && issue.at("fields").any != nil {
		return issue.at("fields", "security").some()
	}
	return false
}

// issue is the key and title. Very old versions of Jira sent comments without their issue.
func (e jiraEvent) issue() (key, title string) {
	if e.p.at("issue").any == nil {
		parts := strings.Split(e.p.at("comment", "self").text(), "/")
		if len(parts) < 3 {
			panic(errShape)
		}
		return parts[len(parts)-3], "Upgrade Jira to get the issue title here."
	}
	return e.p.at("issue", "key").say(), oneLine(e.p.at("issue", "fields", "summary").say())
}

var beforeAPI = regexp.MustCompile(`^(https?://.*)/rest/api/`)

// link leads to the page of the issue, whose address follows from that of the API.
func (e jiraEvent) link() string {
	key, title := e.issue()
	text := key + ": " + title
	if e.p.at("issue").any == nil {
		return text
	}
	base := beforeAPI.FindStringSubmatch(e.p.at("issue", "self").textOr(""))
	if base == nil {
		return text
	}
	return "[" + text + "](" + base[1] + "/browse/" + key + ")"
}

// who is a mention of someone here, or the name that they have there.
func (e jiraEvent) who(u value) (string, error) {
	if u.any == nil {
		return "Someone", nil // such as a rule that did it
	}
	if found, err := e.person(u); err != nil || found != "" {
		return found, err
	}
	return oneLine(u.at("displayName").say()), nil
}

func (e jiraEvent) text(event string) (string, error) {
	if strings.HasPrefix(event, "comment_") {
		return e.comment(event)
	}
	author, err := e.who(e.p.at("user"))
	if err != nil {
		return "", err
	}
	assigned := ""
	if assignee := e.p.at("issue", "fields", "assignee"); assignee.any != nil {
		if assigned, err = e.who(assignee); err != nil {
			return "", err
		}
	}
	note := ""
	if assigned != "" {
		note = " (assigned to " + assigned + ")"
	}
	switch event {
	case "jira:issue_deleted":
		_, title := e.issue()
		end := "."
		if endsInSign(title) {
			end = ""
		}
		return author + " deleted " + e.link() + end, nil
	case "jira:issue_created":
		priority := ""
		if p := e.p.at("issue", "fields", "priority"); p.any != nil {
			priority = " with " + strings.ToLower(p.at("name").say()) + " priority"
		}
		return author + " created " + e.link() + priority + note + ".", nil
	}
	changes := e.changes(assigned)
	if changes == "" && e.fields != nil {
		return "", nil
	}
	return author + " updated " + e.link() + note + ":\n\n" + changes, nil
}

// changes lists what an event changed.
func (e jiraEvent) changes(assigned string) string {
	var out strings.Builder
	log := e.p.at("changelog")
	if log.any == nil {
		return ""
	}
	for _, item := range log.at("items").list() {
		field := item.at("field").say()
		if len(e.fields) > 0 && !slices.Contains(e.fields, field) {
			continue
		}
		from, to := item.at("fromString").textOr(""), item.at("toString").textOr("")
		out.WriteString("* Changed " + field)
		// A description has many lines, and is better read there.
		if strings.ContainsAny(strings.TrimSpace(from+to), "\n\r") || len(from)+len(to) > 400 {
			out.WriteString("\n")
			continue
		}
		if from != "" {
			out.WriteString(" from **" + quiet.Replace(from) + "**")
		}
		switch {
		case field == "assignee" && to != "" && assigned != "":
			out.WriteString(" to " + assigned)
		case to != "":
			out.WriteString(" to **" + quiet.Replace(to) + "**")
		default:
			out.WriteString(" to nothing")
		}
		out.WriteString("\n")
	}
	return out.String()
}

// samePerson compares account IDs, or names where there are none.
func samePerson(a, b value) bool {
	if a.at("accountId").some() && b.at("accountId").some() {
		return a.at("accountId").any == b.at("accountId").any
	}
	return a.at("displayName").textOr("") == b.at("displayName").textOr("")
}

func (e jiraEvent) comment(event string) (string, error) {
	comment := e.p.at("comment")
	author := comment.at("author")
	if author.any == nil {
		author = e.p.at("user")
	}
	who, err := e.who(author)
	if err != nil {
		return "", err
	}
	var body string
	if text, ok := comment.at("body").any.(string); ok {
		if body, err = e.wiki(strings.ReplaceAll(text, "\x00", "")); err != nil {
			return "", err
		}
	} else {
		body = document(comment.at("body"))
	}
	did := map[string]string{"comment_created": "commented", "comment_updated": "updated their comment", "comment_deleted": "deleted their comment"}[event]
	// Someone else can change or delete it.
	other, past := value{}, "updated"
	switch event {
	case "comment_updated":
		other = comment.at("updateAuthor")
	case "comment_deleted":
		other, past = e.p.at("user"), "deleted"
	}
	if other.any != nil && !samePerson(other, author) {
		name := who
		if who, err = e.who(other); err != nil {
			return "", err
		}
		did = past + " a comment by " + name
	}
	if event == "comment_deleted" {
		body = "~~" + body + "~~"
	}
	return who + " " + did + " on " + e.link() + "\n" + quoted(body), nil
}

var (
	wikiRules = []struct {
		from *regexp.Regexp
		to   string
	}{
		{regexp.MustCompile(`\*([^*]+)\*`), "**$1**"},
		{regexp.MustCompile(`bq\. (.*)`), "> $1"},
		{regexp.MustCompile(`(?s)\{quote\}(.*?)\{quote\}`), "~~~ quote\n$1\n~~~"},
		{regexp.MustCompile(`\[([^|~\]]+?)\]`), "[$1]($1)"},
		{regexp.MustCompile(`\[([^|~]+)\|([^\]]*)\]`), "[$1]($2)"},
	}
	wikiCode = regexp.MustCompile(`(?s)\{\{([^*]+?)\}\}|\{noformat\}(.*?)\{noformat\}|\{code[^\n]*?\}(.*?)\{code\}`)
	codeMark = regexp.MustCompile("\x00[0-9]+\x00")
	wikiName = regexp.MustCompile(`\[~(.*?)\]`)
)

// wiki turns the format of Jira's own servers into Markdown, as well as a few rules can.
func (e jiraEvent) wiki(text string) (string, error) {
	// The rules leave code as it is. The text itself has none of these characters.
	var code []string
	text = wikiCode.ReplaceAllStringFunc(text, func(all string) string {
		m := wikiCode.FindStringSubmatch(all)
		if m[1] != "" {
			code = append(code, "`"+m[1]+"`")
		} else {
			fence := "~~~"
			for strings.Contains(m[2]+m[3], fence) {
				fence += "~"
			}
			code = append(code, fence+"\n"+m[2]+m[3]+"\n"+fence)
		}
		return "\x00" + strconv.Itoa(len(code)-1) + "\x00"
	})
	for _, rule := range wikiRules {
		text = rule.from.ReplaceAllString(text, rule.to)
	}
	known := map[string]string{}
	for _, m := range wikiName.FindAllStringSubmatch(text, 20) {
		if _, ok := known[m[1]]; ok {
			continue
		}
		found, err := e.named(m[1])
		if err != nil {
			return "", err
		}
		known[m[1]] = cmp.Or(found, "**"+m[1]+"**")
	}
	text = wikiName.ReplaceAllStringFunc(text, func(all string) string { return cmp.Or(known[all[2:len(all)-1]], all) })
	text = strings.ReplaceAll(text, `\!`, "!")
	return codeMark.ReplaceAllStringFunc(text, func(mark string) string {
		n, _ := strconv.Atoi(strings.Trim(mark, "\x00"))
		return code[n]
	}), nil
}

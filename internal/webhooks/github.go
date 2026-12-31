// Adapted from Zulip: zerver/webhooks/github/view.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Only quotes keep
// mentions as they were written, because anyone can write in a public repository.

package webhooks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// gitHubOptions are what the address of a webhook can ask for.
type gitHubOptions struct {
	branches    *string // only pushes to these, with commas between them
	titles      bool    // the topic is always the same one, so the text has the titles
	repository  bool    // pushes say where
	emoji       bool
	skipPrivate bool
}

// gitHubEvent is a request from GitHub about to become a message.
type gitHubEvent struct {
	gitHubOptions
	p   value
	who string // the person on GitHub, or the one here who says that it's them
}

// errUnknownEvent is an event that has no text here.
type errUnknownEvent string

func (e errUnknownEvent) Error() string { return "webhooks: unknown event " + string(e) }

// quiet keeps a mention from notifying anybody.
var quiet = strings.NewReplacer("@**", "@_**", "@*", "@_*")

// say is a text for one line, such as a title.
func (v value) say() string { return quiet.Replace(v.text()) }

func (v value) link(name, address string) string {
	return "[" + v.at(name).say() + "](" + v.at(address).text() + ")"
}

var (
	pullEvents = map[string]string{
		"opened": "opened_pull_request", "reopened": "opened_pull_request",
		"synchronize": "updated_pull_request", "edited": "updated_pull_request",
		"assigned": "assigned_or_unassigned_pull_request", "unassigned": "assigned_or_unassigned_pull_request",
		"closed":           "closed_pull_request",
		"review_requested": "pull_request_review_requested", "review_request_removed": "pull_request_review_request_removed",
		"ready_for_review": "pull_request_ready_for_review",
		"locked":           "locked_or_unlocked_pull_request", "unlocked": "locked_or_unlocked_pull_request",
		"auto_merge_enabled": "pull_request_auto_merge", "auto_merge_disabled": "pull_request_auto_merge",
		"milestoned": "pull_request_milestoned_or_demilestoned", "demilestoned": "pull_request_milestoned_or_demilestoned",
		"enqueued": "pull_request_enqueued_or_dequeued", "dequeued": "pull_request_enqueued_or_dequeued",
		"labeled": "pull_request_labeled_or_unlabeled", "unlabeled": "pull_request_labeled_or_unlabeled",
		"converted_to_draft": "pull_request_converted_to_draft",
	}
	issueEvents = map[string]string{
		"labeled": "issue_labeled_or_unlabeled", "unlabeled": "issue_labeled_or_unlabeled",
		"milestoned": "issue_milestoned_or_demilestoned", "demilestoned": "issue_milestoned_or_demilestoned",
		"transferred": "issues_transferred",
	}
	sponsorEvents = []string{"cancelled", "created", "edited", "pending_cancellation", "pending_tier_change", "tier_changed"}
	// skippedEvents happen often and say little.
	skippedEvents = []string{"check_suite", "label", "meta", "milestone", "organization", "project_card", "repository_vulnerability_alert"}
	skippedTeams  = []string{"added_to_repository", "created", "deleted", "removed_from_repository"}

	stateEmoji  = map[string]string{"success": ":check:", "failure": ":warning:", "error": ":rotating_light:", "pending": ":time_ticking:"}
	reviewEmoji = map[string]string{"approved": ":thumbs_up:", "changes_requested": ":repeat:", "commented": ":memo:"}
	checkEmoji  = map[string]string{
		"success": ":check:", "failure": ":warning:", "cancelled": ":not_allowed:", "skipped": ":fast_forward:",
		"timed_out": ":times_up:", "action_required": ":wrench:", "neutral": ":minus:", "stale": ":sleeping:",
	}
)

// gitHub reads an event of GitHub. kind is what the header says. event is Zulip's name for
// it, which addresses can filter by, and is empty for one that isn't worth a message.
func gitHub(kind string, p value, options gitHubOptions, account func(login string) (string, error)) (event, topic, text string, err error) {
	defer shaped(&err)
	if skipped(kind, p, options.skipPrivate) {
		return "", "", "", nil
	}
	if event, err = eventName(kind, p, options.branches); event == "" || err != nil {
		return "", "", "", err
	}
	g := gitHubEvent{gitHubOptions: options, p: p}
	if p.at("sender").some() {
		login := p.at("sender", "login").text()
		if g.who, err = account(login); err != nil {
			return "", "", "", err
		}
		g.who = cmp.Or(g.who, login)
	}
	return event, g.topic(event), g.text(event), nil
}

func skipped(kind string, p value, skipPrivate bool) bool {
	action := p.at("action").textOr("")
	if skipPrivate && p.at("repository").some() && p.at("repository", "private").yes() {
		return true
	}
	if action == "edited" && strings.Contains(kind, "comment") && !strings.Contains(kind, "discussion") {
		if before := p.at("changes").at("body"); before.some() && before.at("from").text() == p.at("comment", "body").text() {
			return true
		}
	}
	// Deleting a label takes it from everything, with an event for each.
	return action == "unlabeled" && !p.has("label")
}

func eventName(kind string, p value, branches *string) (string, error) {
	action := p.at("action").textOr("")
	switch kind {
	case "pull_request":
		return pullEvents[action], nil
	case "issues":
		if action == "opened" && p.at("changes").some() && p.at("changes", "old_issue").some() {
			return "issues_opened_via_transfer", nil
		}
		return cmp.Or(issueEvents[action], "issues"), nil
	case "pull_request_review":
		if action == "edited" && !p.at("changes").some() {
			return "", nil // GitHub sends a second one with nothing in it
		}
		return kind, nil
	case "push":
		ref := p.at("ref").text()
		branch, ok := strings.CutPrefix(ref, "refs/heads/")
		switch {
		case !ok:
			return "push_tags", nil
		case strings.HasPrefix(branch, "gh-readonly-queue/"):
			return "", nil
		case branches != nil && !slices.ContainsFunc(strings.Split(*branches, ","), func(b string) bool { return strings.TrimSpace(b) == branch }):
			return "", nil
		}
		return "push_commits", nil
	case "check_run":
		if p.at("check_run", "status").text() != "completed" {
			return "", nil
		}
		return kind, nil
	case "team":
		if action == "edited" {
			return kind, nil
		}
		if slices.Contains(skippedTeams, action) {
			return "", nil
		}
		return "", errUnknownEvent("unsupported team action " + action)
	case "commit_comment", "create", "delete", "deployment", "deployment_status", "discussion", "discussion_comment", "fork", "gollum", "issue_comment",
		"member", "membership", "page_build", "ping", "public", "pull_request_review_comment", "release", "repository_advisory", "repository", "star", "status",
		"team_add", "watch":
		return kind, nil
	}
	if kind == "sponsorship" && slices.Contains(sponsorEvents, action) {
		return action, nil
	}
	if slices.Contains(sponsorEvents, kind) { // Zulip has the action here
		return kind, nil
	}
	if slices.Contains(skippedEvents, kind) {
		return "", nil
	}
	return "", errUnknownEvent(kind + ":" + cmp.Or(action, "???"))
}

func (g gitHubEvent) topic(event string) string {
	p := g.p
	repository := func() string { return p.at("repository", "name").text() }
	numbered := func(kind, name string) string {
		return fmt.Sprintf("%s / %s #%s %s", repository(), kind, p.at(name, "number").number(), p.at(name, "title").text())
	}
	switch {
	case strings.Contains(event, "pull_request"):
		return numbered("PR", "pull_request")
	case strings.HasPrefix(event, "issue"):
		return numbered(g.issueKind(), "issue")
	case strings.HasPrefix(event, "deployment"):
		return repository() + " / Deployment on " + p.at("deployment", "environment").text()
	case event == "membership":
		return p.at("organization", "login").text() + " organization"
	case event == "team":
		return "team " + p.at("team", "name").text()
	case event == "push_commits":
		return repository() + " / " + strings.TrimPrefix(p.at("ref").text(), "refs/heads/")
	case event == "gollum":
		return repository() + " / wiki pages"
	case event == "ping" && !p.has("repository"):
		if p.has("organization") {
			return p.at("organization", "login").text()
		}
		return "sponsors"
	case event == "check_run":
		return repository() + " / checks"
	case strings.HasPrefix(event, "discussion"):
		return fmt.Sprintf("%s discussion #%s: %s", repository(), p.at("discussion", "number").number(), p.at("discussion", "title").text())
	case slices.Contains(sponsorEvents, event):
		return "sponsors"
	}
	return repository()
}

// issueKind tells the comments on a pull request from those on an issue. GitHub has the
// same event for both.
func (g gitHubEvent) issueKind() string {
	if g.p.at("issue").has("pull_request") {
		return "PR"
	}
	return "issue"
}

func (g gitHubEvent) sender() string {
	if g.who == "" {
		panic(errShape)
	}
	return g.who
}

func (g gitHubEvent) repositoryLink() string {
	return g.p.at("repository").link("full_name", "html_url")
}

func (g gitHubEvent) sign(all map[string]string, state string) string {
	if !g.emoji {
		return ""
	}
	return all[state]
}

// title is the title of something if the topic doesn't have it.
func (g gitHubEvent) title(of value) *string {
	if !g.titles {
		return nil
	}
	title := of.at("title").say()
	return &title
}

func (g gitHubEvent) about(name, did string) about {
	of := g.p.at(name)
	return about{who: g.sender(), did: did, url: of.at("html_url").text(), number: of.at("number").number(), title: g.title(of)}
}

// comment is what someone did with a comment.
func (g gitHubEvent) comment(name, kind string) string {
	did := "[commented]"
	if action := g.p.at("action").text(); action != "created" {
		did = action + " a [comment]"
	}
	a := g.about(name, did+"("+g.p.at("comment", "html_url").text()+") on")
	a.kind, a.message = kind, g.p.at("comment", "body").text()
	return a.String()
}

func (g gitHubEvent) text(event string) string {
	p := g.p
	action := func() string { return p.at("action").say() }
	pull := func() string {
		return "[PR #" + p.at("pull_request", "number").number() + "](" + p.at("pull_request", "html_url").text() + ")"
	}
	toOrFrom := func(added string) (string, string) {
		if action() == added {
			return "added", "to"
		}
		return "removed", "from"
	}
	switch event {
	case "commit_comment":
		c := p.at("comment")
		page, _, _ := strings.Cut(c.at("html_url").text(), "#")
		return fmt.Sprintf("%s [commented](%s) on [%s](%s):\n%s", g.sender(), c.at("html_url").text(), short(c.at("commit_id").text()), page, quoted(c.at("body").text()))
	case "create":
		return fmt.Sprintf("%s created %s %s.", g.sender(), p.at("ref_type").say(), p.at("ref").say())
	case "delete":
		return fmt.Sprintf("%s deleted %s %s.", g.sender(), p.at("ref_type").say(), p.at("ref").say())
	case "check_run":
		c, hash := p.at("check_run"), p.at("check_run", "head_sha").text()
		result := c.at("conclusion").say()
		return strings.TrimSpace(fmt.Sprintf("%s Check %s %s (%s). ([%s](%s/commit/%s))", g.sign(checkEmoji, result), c.link("name", "html_url"),
			c.at("status").say(), result, short(hash), p.at("repository", "html_url").text(), hash))
	case "deployment":
		return g.sender() + " created new deployment."
	case "deployment_status":
		state := p.at("deployment_status", "state").say()
		return strings.TrimSpace(g.sign(stateEmoji, state) + " Deployment changed status to " + state + ".")
	case "discussion":
		return g.discussion(action())
	case "discussion_comment":
		return g.comment("discussion", "discussion")
	case "issue_comment":
		return g.comment("issue", g.issueKind())
	case "fork":
		return g.sender() + " forked " + p.at("forkee").link("name", "html_url") + "."
	case "gollum":
		text := g.sender() + ":"
		for _, page := range p.at("pages").list() {
			text += "\n* " + page.at("action").say() + " " + page.link("title", "html_url")
		}
		return text
	case "issues":
		a := g.about("issue", action())
		a.kind = "issue"
		if p.at("assignee").some() {
			a.changed = p.at("assignee", "login").text()
		}
		if a.did != "assigned" && a.did != "unassigned" {
			a.message = p.at("issue", "body").textOr("")
		}
		return a.String()
	case "issue_labeled_or_unlabeled", "issue_milestoned_or_demilestoned":
		issue := "#" + p.at("issue", "number").number()
		if g.titles {
			issue += " " + p.at("issue", "title").say()
		}
		who := "[" + g.sender() + "](" + p.at("sender", "html_url").text() + ")"
		address := p.at("issue", "html_url").text()
		if event == "issue_labeled_or_unlabeled" {
			did, preposition := toOrFrom("labeled")
			return fmt.Sprintf("%s %s the %s label %s [Issue %s](%s).", who, did, p.at("label", "name").say(), preposition, issue, address)
		}
		did, preposition := toOrFrom("milestoned")
		return fmt.Sprintf("%s %s milestone %s %s [issue %s](%s).", who, did, p.at("milestone").link("title", "html_url"), preposition, issue, address)
	case "issues_transferred":
		issue, to := p.at("issue"), p.at("changes", "new_issue")
		return fmt.Sprintf("%s transferred [issue #%s %s](%s) to [%s/#%s](%s).", g.sender(), issue.at("number").number(), issue.at("title").say(), issue.at("html_url").text(),
			p.at("changes", "new_repository", "full_name").say(), to.at("number").number(), to.at("html_url").text())
	case "issues_opened_via_transfer":
		issue, from := p.at("issue"), p.at("changes", "old_issue")
		return fmt.Sprintf("[Issue #%s %s](%s) was transferred from [%s#%s](%s).", issue.at("number").number(), issue.at("title").say(), issue.at("html_url").text(),
			p.at("changes", "old_repository", "full_name").say(), from.at("number").number(), from.at("html_url").text())
	case "member":
		return fmt.Sprintf("%s %s %s to %s.", g.sender(), action(), p.at("member").link("login", "html_url"), p.at("repository").link("name", "html_url"))
	case "membership":
		preposition := "to"
		if action() == "removed" {
			preposition = "from"
		}
		return fmt.Sprintf("%s %s %s %s the %s team.", g.sender(), action(), p.at("member").link("login", "html_url"), preposition, p.at("team", "name").say())
	case "page_build":
		return g.pages()
	case "ping":
		return "GitHub webhook has been successfully configured by " + g.sender() + "."
	case "public":
		return g.sender() + " made the repository " + g.repositoryLink() + " public."
	case "push_commits":
		return g.push()
	case "push_tags":
		did, tag := "moved", quiet.Replace(strings.TrimPrefix(p.at("ref").text(), "refs/tags/"))
		if p.at("created").yes() {
			did = "pushed"
		} else if p.at("deleted").yes() {
			did = "removed"
		}
		if !endsInSign(tag) {
			tag += "."
		}
		return g.sender() + " " + did + " tag " + tag
	case "release":
		r := p.at("release")
		name := cmp.Or(r.at("name").textOr(""), r.at("tag_name").text())
		return fmt.Sprintf("%s %s release [%s](%s) for tag %s.", g.sender(), action(), quiet.Replace(name), r.at("html_url").text(), r.at("tag_name").say())
	case "repository":
		return g.sender() + " " + action() + " the repository " + g.repositoryLink() + "."
	case "repository_advisory":
		advisory := p.at("repository_advisory")
		if action() != "reported" {
			return g.sender() + " published " + advisory.link("ghsa_id", "html_url")
		}
		return fmt.Sprintf("%s reported %s in %s: %s\n\n%s", g.sender(), advisory.link("ghsa_id", "html_url"), p.at("repository", "full_name").say(),
			advisory.at("summary").say(), quoted(advisory.at("description").text()))
	case "star":
		did := "unstarred"
		if action() == "created" {
			did = "starred"
		}
		return fmt.Sprintf("[%s](%s) %s the repository %s.", g.sender(), p.at("sender", "html_url").text(), did, g.repositoryLink())
	case "watch":
		return g.sender() + " starred the repository " + g.repositoryLink() + "."
	case "status":
		state := p.at("state").say()
		status := state
		if p.at("target_url").some() {
			status = "[" + state + "](" + p.at("target_url").text() + ")"
		}
		return strings.TrimSpace(fmt.Sprintf("%s [%s](%s) changed its status to %s.", g.sign(stateEmoji, state), short(p.at("sha").text()), p.at("commit", "html_url").text(), status))
	case "team":
		return g.team()
	case "team_add":
		return "The repository " + g.repositoryLink() + " was added to team " + p.at("team", "name").say() + "."

	case "opened_pull_request", "updated_pull_request":
		request := p.at("pull_request")
		a := g.about("pull_request", action())
		if a.did == "synchronize" {
			a.did = "updated"
		}
		if request.at("assignee").some() {
			a.assignee = request.at("assignee", "login").text()
		}
		if a.did == "opened" || p.at("changes").some() && p.at("changes").has("body") {
			a.message = request.at("body").textOr("")
		}
		if event == "opened_pull_request" {
			a.from, a.to = request.at("head", "label").say(), request.at("base", "label").say()
		}
		return a.String()
	case "assigned_or_unassigned_pull_request":
		a := g.about("pull_request", action())
		a.changed = p.at("assignee", "login").text()
		return a.String()
	case "closed_pull_request":
		a := g.about("pull_request", "closed without merge")
		sign := ":cross_mark:"
		if p.at("pull_request", "merged").yes() {
			a.did, sign = "merged", ":check:"
		}
		if g.emoji {
			a.emoji = sign
		}
		return a.String()
	case "pull_request_ready_for_review":
		return g.sender() + " has marked " + pull() + " as ready for review."
	case "pull_request_auto_merge":
		if action() == "auto_merge_disabled" {
			return g.sender() + " has disabled auto merge for " + pull() + "."
		}
		return g.sender() + " has enabled auto merge for " + pull() + "."
	case "locked_or_unlocked_pull_request":
		if action() == "unlocked" {
			return g.sender() + " has unlocked " + pull() + "."
		}
		why := p.at("pull_request", "active_lock_reason").textOr("")
		if why != "" {
			why = " as " + quiet.Replace(why)
		}
		return g.sender() + " has locked " + pull() + why + " and limited conversation to collaborators."
	case "pull_request_review":
		review := p.at("review")
		a := g.onPull(action(), "PR review", "for", review)
		a.message, a.emoji = review.at("body").textOr(""), g.sign(reviewEmoji, review.at("state").text())
		return a.String()
	case "pull_request_review_comment":
		a := g.onPull(action(), "PR review comment", "on", p.at("comment"))
		if a.did == "created" {
			a.message = p.at("comment", "body").text()
		}
		if g.emoji {
			a.emoji = ":speech_balloon:"
		}
		return a.String()
	case "pull_request_review_requested", "pull_request_review_request_removed":
		var reviewer string
		if p.at("requested_reviewer").some() {
			reviewer = p.at("requested_reviewer").link("login", "html_url")
		} else {
			reviewer = p.at("requested_team").link("name", "html_url")
		}
		request := "PR #" + p.at("pull_request", "number").number()
		if g.titles {
			request += " " + p.at("pull_request", "title").say()
		}
		request = "[" + request + "](" + p.at("pull_request", "html_url").text() + ")."
		if event == "pull_request_review_requested" {
			return g.sender() + " requested " + reviewer + " for a review on " + request
		}
		return g.sender() + " removed the review request for " + reviewer + " from " + request
	case "pull_request_converted_to_draft":
		return g.titled("converted", "to a draft")
	case "pull_request_enqueued_or_dequeued":
		if action() == "enqueued" {
			return g.titled("enqueued", "to the merge queue")
		}
		return g.titled("dequeued", "from the merge queue")
	case "pull_request_milestoned_or_demilestoned":
		a := g.about("pull_request", action())
		a.title = nil
		if a.did == "milestoned" {
			a.after = "to the milestone `" + p.at("pull_request", "milestone", "title").say() + "`"
		} else {
			a.after = "from the milestone `" + p.at("milestone", "title").say() + "`"
		}
		return a.String()
	case "pull_request_labeled_or_unlabeled":
		did, preposition := "added", "on"
		if action() != "labeled" {
			did, preposition = "removed", "from"
		}
		return fmt.Sprintf("%s %s the label `%s` %s %s.", g.sender(), did, p.at("label", "name").say(), preposition, pull())
	}
	return g.sponsors(event)
}

// titled is about a pull request, with its title even if the topic has that.
func (g gitHubEvent) titled(did, after string) string {
	g.titles = true
	a := g.about("pull_request", did)
	a.after = after
	return a.String()
}

// onPull is about something with an address of its own on a pull request.
func (g gitHubEvent) onPull(did, kind, preposition string, of value) about {
	a := about{who: g.sender(), did: did, kind: kind, url: of.at("html_url").text()}
	if g.titles {
		title := preposition + " #" + g.p.at("pull_request", "number").number() + " " + g.p.at("pull_request", "title").say()
		a.title = &title
	}
	return a
}

func (g gitHubEvent) discussion(action string) string {
	p, d := g.p, g.p.at("discussion")
	name := "discussion #" + d.at("number").number()
	if g.titles && action != "created" {
		name += " " + d.at("title").say()
	}
	place := "[" + name + "](" + d.at("html_url").text() + ")"
	did := func(text string) string { return g.sender() + " " + text }
	switch action {
	case "created":
		return did("created " + place + " in " + d.at("category", "name").say() + ":\n\n" + quoted("### "+d.at("title").text()+"\n"+d.at("body").textOr("")))
	case "deleted":
		return did("deleted " + name + ".")
	case "closed":
		return did("closed " + place + " as " + d.at("state_reason").say() + ".")
	case "locked":
		if why := d.at("active_lock_reason").textOr(""); why != "" {
			place += " as " + quiet.Replace(why)
		}
		return did("locked " + place + ".")
	case "labeled":
		return did("added the " + p.at("label", "name").say() + " label to " + place + ".")
	case "unlabeled":
		return did("removed the " + p.at("label", "name").say() + " label from " + place + ".")
	case "category_changed":
		return did("changed the category of " + place + " from " + p.at("changes", "category", "from", "name").say() + " to " + d.at("category", "name").say() + ".")
	case "transferred":
		return did(fmt.Sprintf("transferred %s from %s to %s as [discussion #%s](%s).", name, p.at("repository", "name").say(), p.at("changes", "new_repository", "name").say(),
			p.at("changes", "new_discussion", "number").number(), d.at("html_url").text()))
	case "answered":
		a := p.at("answer")
		return did("marked [comment #" + a.at("id").number() + "](" + a.at("html_url").text() + ") as the answer:\n\n" + quoted(a.at("body").text()))
	case "unanswered":
		a := p.at("old_answer")
		return did("marked [comment #" + a.at("id").number() + "](" + a.at("html_url").text() + ") as not the answer.")
	case "edited":
		if p.at("changes").has("body") {
			return did("edited " + place + ":\n\n" + quoted(d.at("body").textOr("")))
		}
		return did("edited the title of " + place + ":\n\n" + quoted("### "+d.at("title").text()))
	}
	return did(action + " " + place + ".") // pinned, reopened and so on
}

func (g gitHubEvent) push() string {
	p := g.p
	made := push{who: g.sender(), compare: p.at("compare").text(), branch: quiet.Replace(strings.TrimPrefix(p.at("ref").text(), "refs/heads/")),
		deleted: p.at("deleted").yes(), forced: p.at("forced").yes()}
	if g.repository {
		made.repository, made.reposLink = p.at("repository", "full_name").say(), p.at("repository", "html_url").text()
	}
	for _, c := range p.at("commits").list() {
		by := c.at("author")
		name := quiet.Replace(by.at("username").textOr(""))
		if name == "" {
			name = by.at("name").say()
		}
		made.commits = append(made.commits, commit{name, c.at("id").text(), c.at("url").text(), c.at("message").say()})
	}
	return made.String()
}

func (g gitHubEvent) pages() string {
	build := g.p.at("build")
	status := build.at("status").textOr("null")
	did := map[string]string{"null": "has yet to be built", "building": "is being built", "errored": "has failed", "built": "has finished building"}[status]
	did = cmp.Or(did, "is "+quiet.Replace(status))
	if message := build.at("error", "message").textOr(""); message != "" && status == "errored" {
		did += ": \n" + quoted(message)
	}
	return "GitHub Pages build, triggered by " + build.at("pusher", "login").text() + ", " + did + "."
}

func (g gitHubEvent) team() string {
	changes, team := g.p.at("changes"), g.p.at("team")
	switch {
	case changes.has("description"):
		return g.sender() + " changed the team description to:\n\n" + quoted(team.at("description").textOr(""))
	case changes.has("name"):
		return "Team `" + changes.at("name", "from").say() + "` was renamed to `" + team.at("name").say() + "`."
	case changes.has("privacy"):
		return "Team visibility changed to `" + team.at("privacy").say() + "`"
	}
	names := []string{}
	for name := range changes.any.(map[string]any) {
		names = append(names, quiet.Replace(name))
	}
	slices.Sort(names)
	return "Team has changes to `" + strings.Join(names, "/") + "` data."
}

func (g gitHubEvent) sponsors(event string) string {
	p := g.p
	tier := func() string { return p.at("sponsorship", "tier", "name").say() }
	before := func() string { return p.at("changes", "tier", "from", "name").say() }
	day := func() string {
		text := p.at("effective_date").text()
		date, err := time.Parse(time.DateOnly, text[:min(len(text), 10)])
		if err != nil {
			panic(errShape)
		}
		return date.Format("January 02, 2006")
	}
	switch event {
	case "cancelled":
		return g.sender() + " cancelled their " + tier() + " subscription."
	case "created":
		return g.sender() + " subscribed for " + tier() + "."
	case "edited":
		return g.sender() + " changed who can see their sponsorship from " + p.at("changes", "privacy_level", "from").say() + " to " + p.at("sponsorship", "privacy_level").say() + "."
	case "pending_cancellation":
		return g.sender() + "'s " + tier() + " subscription will be cancelled on " + day() + "."
	case "pending_tier_change":
		return g.sender() + "'s subscription will change from " + before() + " to " + tier() + " on " + day() + "."
	}
	return g.sender() + " changed their subscription from " + before() + " to " + tier() + "."
}

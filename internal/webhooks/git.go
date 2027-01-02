// Adapted from Zulip: zerver/lib/webhooks/git.py and get_unused_fence in
// zerver/lib/markdown/fenced_code.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with only what GitHub needs.

package webhooks

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	maxCommits = 20
	maxAuthors = 3
)

var fences = regexp.MustCompile("(?m)^ {0,3}(`{3,})")

// quoted is a text in a quote that nothing in the text can end. Mentions in a quote
// don't notify anybody.
func quoted(text string) string { return fenced("quote", text) }

// fenced is a block that nothing in the text ends.
func fenced(kind, text string) string {
	// Markdown takes these for the end of a line too, and leaves out the last two: without
	// them, a line can begin with a fence that didn't before.
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x02", "", "\x03", "").Replace(text)
	fence := "```"
	for _, m := range fences.FindAllStringSubmatch(text, -1) {
		if len(m[1]) >= len(fence) {
			fence = m[1] + "`"
		}
	}
	if kind != "" {
		kind = " " + kind
	}
	return fence + kind + "\n" + text + "\n" + fence
}

func short(hash string) string { return hash[:min(len(hash), 11)] }

// endsInSign says whether a title or name has a sign at its end already.
func endsInSign(text string) bool {
	return text != "" && strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", rune(text[len(text)-1]))
}

// about is something that happened to an issue, a pull request or the like.
type about struct {
	who, did, kind, url   string
	number                string
	title                 *string // nil when the topic has it already
	assignee              string
	changed               string // who was assigned or isn't any more
	from, to              string // branches
	message, after, emoji string
}

func (a about) String() string {
	did := map[string]string{"enqueued": "added", "dequeued": "removed", "milestoned": "linked", "demilestoned": "unlinked"}[a.did]
	s := a.who + " " + cmp.Or(did, a.did)
	switch a.did {
	case "assigned":
		s += " " + a.changed + " to"
	case "unassigned":
		s += " " + a.changed + " from"
	}
	s += " [" + cmp.Or(a.kind, "PR")
	if a.number != "" {
		s += " #" + a.number
	}
	if a.title != nil {
		s += " " + *a.title
	}
	s += "](" + a.url + ")"
	if a.from != "" && a.to != "" {
		s += " from `" + a.from + "` to `" + a.to + "`"
	}
	if a.assignee != "" {
		s += " (assigned to " + a.assignee + ")"
	}
	if a.after != "" {
		s += " " + a.after
	}
	if a.assignee != "" || a.from != "" && a.to != "" || a.title == nil || !endsInSign(*a.title) {
		if a.message != "" {
			s += ":"
		} else {
			s += "."
		}
	}
	if a.emoji != "" {
		s = a.emoji + " " + s
	}
	if a.message != "" {
		s += "\n\n" + quoted(a.message)
	}
	return s
}

type commit struct{ author, hash, url, message string }

// push is what someone pushed to a branch.
type push struct {
	who, compare, branch  string
	commits               []commit
	deleted, forced       bool
	repository, reposLink string // empty when the topic says it
}

func (p push) String() string {
	if len(p.commits) == 0 {
		did := "pushed"
		if p.deleted {
			did = "deleted"
		} else if p.forced {
			did = "force pushed"
		}
		return fmt.Sprintf("%s [%s](%s) the branch %s.", p.who, did, p.compare, p.branch)
	}
	did, s := "pushed", ""
	if p.forced {
		did = "force pushed"
	}
	if len(p.commits) > 1 {
		s = "s"
	}
	text := fmt.Sprintf("%s [%s](%s) %d commit%s to branch %s", p.who, did, p.compare, len(p.commits), s, p.branch)
	if p.repository != "" {
		text += " of [" + p.repository + "](" + p.reposLink + ")"
	}
	text += "."
	if by := authors(p.commits); len(by) > 1 || by[0].name != p.who {
		text += " Commits by "
		for i, a := range by {
			switch {
			case i > 0 && i == len(by)-1:
				text += " and "
			case i > 0:
				text += ", "
			}
			text += fmt.Sprintf("%s (%d)", a.name, a.commits)
		}
		text += "."
	}
	text += "\n"
	for _, c := range p.commits[:min(len(p.commits), maxCommits)] {
		first, _, _ := strings.Cut(c.message, "\n")
		text += fmt.Sprintf("\n* %s ([%s](%s))", first, short(c.hash), c.url)
	}
	if more := len(p.commits) - maxCommits; more > 0 {
		text += fmt.Sprintf("\n[and %d more commit(s)]", more)
	}
	return text
}

type author struct {
	name    string
	commits int
}

// authors are those with the most commits, and the others together.
func authors(commits []commit) []author {
	count := map[string]int{}
	for _, c := range commits {
		count[c.author]++
	}
	all := []author{}
	for name, n := range count {
		all = append(all, author{name, n})
	}
	slices.SortFunc(all, func(a, b author) int {
		return cmp.Or(cmp.Compare(b.commits, a.commits), strings.Compare(a.name, b.name))
	})
	if len(all) > maxAuthors {
		others := author{name: "others"}
		for _, a := range all[maxAuthors:] {
			others.commits += a.commits
		}
		all = append(all[:maxAuthors], others)
	}
	return all
}

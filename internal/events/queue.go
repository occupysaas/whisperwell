// Adapted from Zulip: zerver/tornado/event_queue.py, zerver/lib/narrow_predicate.py and
// zerver/lib/narrow_helpers.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. A queue is a place in the log of events,
// and not a list of its own.

package events

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Format is how a program wants its messages.
type Format struct {
	Markdown, Gravatar, EmptyTopic bool
	// Domain is for addresses that stand in for hidden ones.
	Domain string
}

// Message is a message that an event is about. It's the same for all who get it.
type Message struct {
	mentions   map[int64][]string
	MutedBy    []int64 `json:"-"` // sorted when the message was sent
	id, sender int64
	channel    *string
	topic      string
	client     string
	read       bool // by its sender
	show       func(Format) any
	size       int

	mu   sync.Mutex
	made map[Format]made
}

// SetMentions records immutable flags before the message enters the cache.
func (m *Message) SetMentions(person int64, flags []string) {
	if m.mentions == nil {
		m.mentions = map[int64][]string{}
	}
	m.mentions[person] = flags
	m.size += 64 + 16*len(flags)
}

type made struct {
	json   json.RawMessage
	sender string // the address
}

// mostForms is how many forms of a message are kept. A few programs ask for others.
const mostForms = 4

// NewMessage makes a message. show gives it the form for a program, once for each.
// read is whether its sender had read it at once, and length is how long its text is.
func NewMessage(id, sender int64, channel *string, topic, client string, read bool, length int, show func(Format) any) *Message {
	// Each form is kept with some more than the text.
	size := 1000 + (1+mostForms)*(length+1000)
	return &Message{id: id, sender: sender, channel: channel, topic: topic, client: client, read: read, size: size, show: show, made: map[Format]made{}}
}

func (m *Message) in(f Format) (made, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if done, ok := m.made[f]; ok {
		return done, nil
	}
	data, err := json.Marshal(m.show(f))
	if err != nil {
		return made{}, err
	}
	var sender struct {
		Email string `json:"sender_email"`
	}
	if err := json.Unmarshal(data, &sender); err != nil {
		return made{}, err
	}
	done := made{data, sender.Email}
	if len(m.made) < mostForms {
		m.made[f] = done
	}
	return done, nil
}

// options are what a program asked for when it registered.
type options struct {
	SimplePresence bool        `json:"simple_presence,omitempty"`
	Types          []string    `json:"types"` // nil is all
	Public         bool        `json:"public,omitempty"`
	Narrow         [][2]string `json:"narrow,omitempty"`
	Markdown       bool        `json:"markdown,omitempty"`
	Gravatar       bool        `json:"gravatar,omitempty"`
	// EmptyTopic says that it knows the topic without a name.
	EmptyTopic      bool `json:"empty_topic,omitempty"`
	BulkDeletion    bool `json:"bulk_message_deletion,omitempty"`
	IndividualEmoji bool `json:"individual_emoji,omitempty"`
	ChannelTyping   bool `json:"channel_typing,omitempty"`
	Archived        bool `json:"archived,omitempty"` // it knows archived channels
	// Deactivated says that it knows groups that are turned off.
	Deactivated bool   `json:"deactivated,omitempty"`
	Client      string `json:"client"`
}

// queue is a program that waits for events.
type queue struct {
	options
	name    string
	person  int64
	domain  string
	guest   bool
	wide    bool  // it also gets messages of public channels
	started int64 // where it began
	place   int64 // how far it has confirmed
	known   []int64
}

func (q *queue) format() Format {
	return Format{Markdown: q.Markdown, Gravatar: q.Gravatar, EmptyTopic: q.EmptyTopic, Domain: q.domain}
}

type answer int

const (
	no answer = iota
	yes
	maybe // the message isn't in memory
)

// concerned says whether an event is for the person, as far as memory knows.
func (q *queue) concerned(e *event) bool {
	if _, named := slices.BinarySearch(e.people, q.person); named || e.wide && q.wide {
		return true
	}
	_, skipped := slices.BinarySearch(e.skipped, q.person)
	return e.members && !skipped
}

// takes says whether the program asked for events of a kind. The older kind for muted
// topics doesn't come beside the newer one.
func (q *queue) takes(kind string) bool {
	return q.Types == nil || slices.Contains(q.Types, kind) && (kind != "muted_topics" || !slices.Contains(q.Types, "user_topic"))
}

// wants says whether an event that the person may see is for this queue.
func (q *queue) wants(e *event, after int64) answer {
	if e.place <= after || e.kind == "access" || slices.Contains(q.known, e.row) || !q.takes(e.kind) {
		return no
	}
	if c := e.change; c != nil {
		switch {
		// For a program that doesn't know archived channels, it's gone.
		case e.hidden && !q.Archived && c.Op != "delete" && c.Op != "remove" && c.Property != "is_archived":
			return no
		case !e.filled && !c.personal():
			return maybe
		case q.guest && e.members:
			// They may have become one since then. The log knows what they may still see.
			if _, named := slices.BinarySearch(e.people, q.person); !named && !e.fromLog {
				return maybe
			}
		}
		return yes
	}
	m := e.message
	if m == nil {
		return maybe
	}
	// Two programs that copy messages between two servers would never stop.
	if strings.Contains(m.client, "mirror") && strings.EqualFold(m.client, q.Client) {
		return no
	}
	for _, term := range q.Narrow {
		if !q.matches(term[0], term[1], m) {
			return no
		}
	}
	return yes
}

func (q *queue) matches(operator, operand string, m *Message) bool {
	switch operator {
	case "channel", "stream":
		return m.channel != nil && strings.EqualFold(operand, *m.channel)
	case "topic":
		// As the program sees it, which may not know the topic without a name.
		return m.channel != nil && (strings.EqualFold(operand, m.topic) || m.topic == "" && strings.EqualFold(operand, emptyTopic))
	case "sender":
		form, err := m.in(q.format())
		return err == nil && strings.EqualFold(operand, form.sender)
	}
	switch operand {
	case "dm", "private":
		return m.channel == nil
	case "mentioned":
		return slices.ContainsFunc(m.mentions[q.person], func(flag string) bool { return strings.HasSuffix(flag, "mentioned") })
	case "alerted":
		return slices.Contains(m.mentions[q.person], "has_alert_word")
	case "unread":
		return !q.hasRead(m)
	case "resolved":
		return m.channel != nil && strings.HasPrefix(m.topic, "✔ ")
	}
	return false
}

// hasRead says whether the person had read the message when it was sent.
func (q *queue) hasRead(m *Message) bool {
	_, muted := slices.BinarySearch(m.MutedBy, q.person)
	return muted || m.sender == q.person && m.read
}

// emptyTopic stands for the topic without a name.
const emptyTopic = "general chat"

// checkNarrow refuses filters that can't be used for events.
func checkNarrow(narrow [][2]string) error {
	for _, term := range narrow {
		switch term[0] {
		case "channel", "stream", "topic", "sender":
		case "is":
			// Zulip takes any other text and then finds nothing. For starred it
			// always does, because no message has a star when it's sent.
			if !slices.Contains([]string{"dm", "private", "resolved", "unread", "mentioned", "alerted", "starred"}, term[1]) {
				return zulipapi.Fail(fmt.Sprintf("Operand %s not supported.", term[1]))
			}
		default:
			return zulipapi.Fail(fmt.Sprintf("Operator %s not supported.", term[0]))
		}
	}
	return nil
}

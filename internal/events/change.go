package events

import (
	"context"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
)

// Change is an event that isn't a message.
type Change struct {
	Kind, Op, Property string
	Object             int64   // the channel, folder, person or group
	Note               string  // what nobody can read any more
	About              []int64 // who came or went, or an order. Nil is everyone who is there now
	Everyone           bool    // it isn't only for certain people
}

// Reader is the person whom an event is for.
type Reader struct {
	SimplePresence  bool
	ID              int64
	Guest           bool
	BulkDeletion    bool
	IndividualEmoji bool
	ChannelTyping   bool   // it knows who is typing in channels
	Archived        bool   // the program knows archived channels
	Deactivated     bool   // it knows groups that are turned off
	EmptyTopic      bool   // it knows the topic without a name
	Domain          string // for addresses that stand in for hidden ones
}

// Read makes what programs get for a change, with the values that tx sees. For one
// that is the same for all, to is nil. One change can become several events, or none
// if the reader may not see it any more.
type Read func(ctx context.Context, tx pgx.Tx, to *Reader, c Change) ([]map[string]any, error)

// Kind says who reads the changes of a kind.
func (s *Service) Kind(name string, read Read) {
	if s.kinds == nil {
		s.kinds = map[string]Read{}
	}
	s.kinds[name] = read
}

// personal says whether what a program gets depends on whom it's for.
func (c *Change) personal() bool {
	switch c.Kind {
	case "stream":
		return c.Property == "first_message_id" || c.Op == "create" || c.Property == "is_archived"
	case "subscription":
		return c.Op == "add" || c.Op == "update" || c.Op == "peer_add" && c.About == nil
	case "default_streams":
		return !c.Everyone
	case "realm_user":
		return c.Op == "add" || c.Property == "delivery_email" || c.Property == "new_email" || c.Property == "timezone" || c.Property == "custom_profile_field"
	case "update_message_flags":
		return c.Op == "remove" && c.Property == "read" // with details about the messages
	case "delete_message", "update_message", "reaction", "submessage", "realm_emoji", "muted_topics", "user_topic", "presence", "user_status", "realm_bot", "typing", "typing_edit_message":
		return true
	case "user_group":
		return c.Op == "update" && c.Note != "" // the group is turned off, or was
	}
	return false
}

func (s *Service) readChange(ctx context.Context, tx pgx.Tx, to *Reader, c Change) ([]map[string]any, error) {
	read := s.kinds[c.Kind]
	if read == nil {
		return nil, nil // a newer server saved it
	}
	return read(ctx, tx, to, c)
}

// render makes what a program gets for its events, in their order. tx is nil if none
// of them is personal.
func (s *Service) render(ctx context.Context, tx pgx.Tx, q *queue, all []*event) ([]any, error) {
	list := []any{}
	for _, e := range all {
		if e.change == nil {
			one, err := q.message(e)
			if err != nil {
				return nil, err
			}
			list = append(list, one)
			continue
		}
		bodies := e.bodies
		if e.change.personal() {
			var err error
			if bodies, err = s.readChange(ctx, tx, &Reader{SimplePresence: q.SimplePresence, BulkDeletion: q.BulkDeletion, IndividualEmoji: q.IndividualEmoji, ChannelTyping: q.ChannelTyping, ID: q.person, Guest: q.guest, Archived: q.Archived, Deactivated: q.Deactivated, EmptyTopic: q.EmptyTopic, Domain: q.domain}, *e.change); err != nil {
				return nil, err
			}
		}
		for i, body := range bodies {
			one := maps.Clone(body) // others get the same one
			if kind, ok := one["type"].(string); ok && q.Types != nil && !slices.Contains(q.Types, kind) {
				continue // it comes along with another kind
			}
			if one["id"] = e.place*steps + int64(i); one["type"] == nil {
				one["type"] = e.kind
			}
			list = append(list, one)
		}
	}
	return list, nil
}

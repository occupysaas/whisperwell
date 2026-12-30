package events

import (
	"testing"
)

// Memory has a limit in bytes too, and a message counts with its text.
func TestMemory(t *testing.T) {
	s := &Service{}
	s.init()
	old := mostRecent
	mostRecent = 1 << 30
	defer func() { mostRecent = old }()
	const length = 100_000
	for i := range int64(500) {
		id := i + 1
		s.give([]*event{{place: id, kind: "message", messageID: &id, message: NewMessage(id, 1, nil, "", "", false, length, func(Format) any { return nil })}})
	}
	if s.size > mostSize || len(s.recent)*length > mostSize || len(s.recent) == 0 {
		t.Errorf("%d messages in memory, counted as %d bytes", len(s.recent), s.size)
	}
	if first := s.recent[0].place; s.from != first-1 || s.place != 500 {
		t.Errorf("memory begins after %d and ends at %d, but its first event is %d", s.from, s.place, first)
	}
}

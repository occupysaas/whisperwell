// Package events tells waiting programs what changes. The log of events is in the
// database, so any server can answer for any queue, also after a restart.
package events

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Service answers the operations for events. Run has to run for them to arrive.
type Service struct {
	DB   *pgxpool.Pool
	Auth *auth.Service
	// Domain is for addresses that stand in for hidden ones.
	Domain func(*zulipapi.Call) string
	// Version is what runs. Programs hear when it's another one than before.
	Version string
	// Messages reads messages that events are about. One that is gone is left out.
	Messages func(ctx context.Context, tx pgx.Tx, ids []int64) ([]*Message, error)

	states map[string]State
	kinds  map[string]Read

	once sync.Once
	// saved says that there may be events without a place, and placed that there may be
	// new ones with one.
	saved, placed chan struct{}

	mu sync.Mutex
	// place is how far this server has read the log, and recent has the events after
	// from and up to place, without gaps.
	place, from int64
	recent      []*event
	size        int                        // of recent, more or less
	waiting     map[string]*waiter         // by queue
	of          map[int64]map[*waiter]bool // by person
	wide        map[*waiter]bool           // those that also want public channels
	used        map[string]int64           // queues since the last save, and what they confirmed
	stopped     bool
}

// Most of what stays in memory.
var (
	mostRecent = 10_000
	mostSize   = 32 << 20
)

const (
	// atOnce is how many events are read from the log in one go.
	atOnce = 1000
	// look is how often the log is read without a reason, if a notification was lost.
	look = time.Second
)

// event is one in the log.
type event struct {
	place, row   int64
	kind         string
	messageID    *int64
	people       []int64 // who gets it, sorted
	wide         bool    // so do others who ask for public channels
	queue, local *string
	message      *Message

	// For all others.
	change  *Change
	members bool    // all others get it too
	skipped []int64 // but not these, sorted
	fromLog bool    // it was read for one person
	hidden  bool    // its channel is archived, or was
	filled  bool    // bodies has what it says, unless that depends on the reader
	bodies  []map[string]any
}

func (e *event) size() int {
	n := 200 + 8*(len(e.people)+len(e.skipped))
	if e.change != nil {
		n += 3000 + 40*len(e.change.About) + 2*len(e.change.Note)
	}
	if e.message != nil {
		n += e.message.size + 8*len(e.message.MutedBy)
	}
	return n
}

func (s *Service) init() {
	s.once.Do(func() {
		s.saved, s.placed = make(chan struct{}, 1), make(chan struct{}, 1)
		s.waiting, s.of, s.wide, s.used = map[string]*waiter{}, map[int64]map[*waiter]bool{}, map[*waiter]bool{}, map[string]int64{}
	})
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default: // it will look anyway
	}
}

// Saved says that something was saved that may have an event.
func (s *Service) Saved() {
	s.init()
	poke(s.saved)
}

// Local remembers what the program that sends a message calls it, for its own queue.
func Local(ctx context.Context, tx pgx.Tx, message, sender int64, queue, local string) error {
	if len(local) > 200 {
		return nil // no program has such a name
	}
	_, err := tx.Exec(ctx, `UPDATE events SET queue = $3, local_id = $4 WHERE message_id = $1 AND place IS NULL
		AND EXISTS (SELECT FROM event_queues WHERE name = $3 AND user_id = $2)`, message, sender, savable(queue), savable(local))
	return err
}

// Run reads the log until ctx ends, and then ends all requests that wait.
func (s *Service) Run(ctx context.Context) {
	s.init()
	var all sync.WaitGroup
	all.Go(func() { s.listen(ctx) })
	all.Go(func() { s.repeat(ctx, s.saved, look, "number events", s.number) })
	all.Go(func() { s.repeat(ctx, nil, time.Minute, "save the use of event queues", s.save) })
	all.Go(func() { s.repeat(ctx, nil, time.Minute, "clean up events", s.clean) })
	all.Go(func() {
		started := false
		s.repeat(ctx, s.placed, look, "read events", func(ctx context.Context) error {
			if !started {
				if s.Version != "" {
					if _, err := s.DB.Exec(ctx, "SELECT tell_version($1)", s.Version); err != nil {
						return err
					}
					poke(s.saved)
				}
				if err := s.start(ctx); err != nil {
					return err
				}
				started = true
			}
			return s.follow(ctx)
		})
	})
	all.Wait()
	s.mu.Lock()
	s.stopped = true
	for _, w := range s.waiting {
		s.end(w, stopping)
	}
	s.mu.Unlock()
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.save(last); err != nil {
		slog.Error("save the use of event queues", "error", err)
	}
}

// repeat does something whenever it's asked to, and every so often.
func (s *Service) repeat(ctx context.Context, asked <-chan struct{}, every time.Duration, what string, do func(context.Context) error) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := do(ctx); err != nil && ctx.Err() == nil {
			slog.Error(what, "error", err)
			select { // not at once, even if asked
			case <-ctx.Done():
			case <-time.After(look):
			}
		}
		select {
		case <-ctx.Done():
		case <-asked:
		case <-ticker.C:
		}
	}
}

// listen hears from all servers that there are new events. Without it they'd be a
// second late.
func (s *Service) listen(ctx context.Context) {
	for ctx.Err() == nil {
		err := func() error {
			held, err := s.DB.Acquire(ctx)
			if err != nil {
				return err
			}
			conn := held.Hijack() // it isn't fit for others afterwards
			defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
			if _, err := conn.Exec(ctx, "LISTEN whisperwell_events; LISTEN whisperwell_saved"); err != nil {
				return err
			}
			poke(s.saved) // nobody heard what came before
			poke(s.placed)
			for {
				heard, err := conn.WaitForNotification(ctx)
				if err != nil {
					return err
				}
				if heard.Channel == "whisperwell_saved" {
					poke(s.saved)
				} else {
					poke(s.placed)
				}
			}
		}()
		if ctx.Err() == nil {
			slog.Error("listen for events", "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(look):
			}
		}
	}
}

func (s *Service) number(ctx context.Context) error {
	for more := true; more; {
		if err := s.DB.QueryRow(ctx, "SELECT number_events()").Scan(&more); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) clean(ctx context.Context) error {
	for more := true; more; {
		if err := s.DB.QueryRow(ctx, "SELECT clean_events()").Scan(&more); err != nil {
			return err
		}
	}
	return nil
}

// save writes which queues were used, all in one statement.
func (s *Service) save(ctx context.Context) error {
	s.mu.Lock()
	used := s.used
	s.used = map[string]int64{}
	for name := range s.waiting {
		if _, ok := used[name]; !ok {
			used[name] = 0
		}
	}
	s.mu.Unlock()
	if len(used) == 0 {
		return nil
	}
	names, places := make([]string, 0, len(used)), make([]int64, 0, len(used))
	for name := range used {
		names = append(names, name)
	}
	slices.Sort(names) // two servers may have the same ones
	for _, name := range names {
		places = append(places, used[name])
	}
	_, err := s.DB.Exec(ctx, `WITH used AS (SELECT * FROM unnest($1::text[], $2::bigint[]) AS u(name, place)),
			held AS (SELECT q.name FROM event_queues q JOIN used USING (name) ORDER BY q.name FOR UPDATE OF q)
		UPDATE event_queues q SET seen_at = now(), place = greatest(q.place, u.place) FROM used u JOIN held USING (name) WHERE q.name = u.name`, names, places)
	if err != nil {
		s.mu.Lock()
		for name, place := range used {
			s.used[name] = max(s.used[name], place)
		}
		s.mu.Unlock()
	}
	return err
}

// view sees one state of the database.
func (s *Service) view(ctx context.Context, question func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, question)
}

// start begins at the end of the log. Queues that are behind read it by themselves.
func (s *Service) start(ctx context.Context) error {
	var last int64
	if err := s.DB.QueryRow(ctx, "SELECT last FROM event_log").Scan(&last); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.place, s.from, s.recent, s.size = last, last, nil, 0
	for _, w := range s.waiting {
		s.end(w, again)
	}
	return nil
}

// follow reads what is new in the log and gives it to those who wait.
func (s *Service) follow(ctx context.Context) error {
	for {
		s.mu.Lock()
		place, some := s.place, len(s.waiting) > 0
		s.mu.Unlock()
		var fresh []*event
		var removed int64
		err := s.view(ctx, func(tx pgx.Tx) (err error) {
			if err := tx.QueryRow(ctx, "SELECT removed FROM event_log").Scan(&removed); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT e.place, e.row_id, e.kind, e.message_id, e.queue, e.local_id,
					e.public AND (e.kind = 'access' OR EXISTS (SELECT FROM messages m JOIN channels c USING (channel_id) WHERE m.message_id = e.message_id AND NOT c.private)),
					CASE e.kind WHEN 'message' THEN ARRAY(SELECT told(e.message_id)) WHEN 'access' THEN e.people ELSE a.people END,
					coalesce(e.op, ''), coalesce(e.object_id, 0), coalesce(e.property, ''), coalesce(e.note, ''), e.about, coalesce(a.members, false), e.skipped, coalesce(a.hidden, false)
				FROM events e LEFT JOIN LATERAL told_about(e) a ON e.kind NOT IN ('message', 'access')
				WHERE e.place > $1 ORDER BY e.place LIMIT $2`, place, atOnce)
			if err != nil {
				return err
			}
			fresh, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*event, error) {
				var e event
				var c Change
				err := row.Scan(&e.place, &e.row, &e.kind, &e.messageID, &e.queue, &e.local, &e.wide, &e.people,
					&c.Op, &c.Object, &c.Property, &c.Note, &c.About, &e.members, &e.skipped, &e.hidden)
				if e.kind != "message" && e.kind != "access" {
					c.Kind, c.Everyone, e.change, e.wide = e.kind, e.members, &c, false
				}
				return &e, err
			})
			if err != nil || !some {
				return err // whoever comes later reads the messages from the log
			}
			return s.fill(ctx, tx, fresh)
		})
		if err != nil {
			return err
		}
		if removed > place {
			return s.start(ctx) // this server was away for days
		}
		if len(fresh) == 0 {
			return nil
		}
		for _, e := range fresh {
			slices.Sort(e.people)
			slices.Sort(e.skipped)
		}
		s.give(fresh)
		if len(fresh) < atOnce {
			return nil
		}
	}
}

// fill reads the messages that events are about, and what others say to everyone.
func (s *Service) fill(ctx context.Context, tx pgx.Tx, all []*event) error {
	ids := []int64{}
	for _, e := range all {
		if e.change != nil && !e.change.personal() {
			var err error
			if e.bodies, err = s.readChange(ctx, tx, nil, *e.change); err != nil {
				return err
			}
		}
		e.filled = true
		if e.messageID != nil {
			ids = append(ids, *e.messageID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	found, err := s.Messages(ctx, tx, ids)
	if err != nil {
		return err
	}
	byID := map[int64]*Message{}
	for _, m := range found {
		byID[m.id] = m
	}
	for _, e := range all {
		if e.messageID != nil {
			e.message = byID[*e.messageID]
		}
	}
	return nil
}

// give puts new events in memory and gives them to those who wait.
func (s *Service) give(fresh []*event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ready := map[*waiter]bool{}
	offer := func(w *waiter, e *event) {
		if w.over {
			return
		}
		switch w.queue.wants(e, w.after) {
		case yes:
			w.found = append(w.found, e)
			ready[w] = true
		case maybe: // it came too late to be read with the others
			s.end(w, again)
		}
	}
	for _, e := range fresh {
		s.recent = append(s.recent, e)
		s.size += e.size()
		s.place = e.place
		for _, person := range e.people {
			for w := range s.of[person] {
				if e.kind == "access" {
					s.end(w, again) // also if it has something: that isn't sent
				} else {
					offer(w, e)
				}
			}
		}
		if e.members {
			for _, w := range s.waiting {
				if _, named := slices.BinarySearch(e.people, w.queue.person); !named && w.queue.concerned(e) {
					offer(w, e)
				}
			}
		}
		if e.wide {
			for w := range s.wide {
				if e.kind == "access" {
					s.end(w, again)
				} else if _, told := slices.BinarySearch(e.people, w.queue.person); !told {
					offer(w, e)
				}
			}
		}
	}
	for w := range ready {
		if !w.over {
			s.end(w, found)
		}
	}
	drop := 0
	for ; drop < len(s.recent) && (len(s.recent)-drop > mostRecent || s.size > mostSize); drop++ {
		s.size -= s.recent[drop].size()
		s.from = s.recent[drop].place
	}
	if drop > 0 {
		s.recent = slices.Clone(s.recent[drop:]) // so that the old ones go
	}
}

// Why a request stopped waiting.
type reason int

const (
	found    reason = iota // it has events
	again                  // something about it may have changed: look at everything again
	replaced               // another request came for the same queue
	stopping               // the server stops
)

// waiter is a request that waits.
type waiter struct {
	queue *queue
	after int64 // it knows everything up to here
	found []*event
	over  bool
	why   reason
	done  chan struct{}
}

// end lets a request go on. The caller holds the lock.
func (s *Service) end(w *waiter, why reason) {
	if w.over {
		return
	}
	w.over, w.why = true, why
	if s.waiting[w.queue.name] == w {
		delete(s.waiting, w.queue.name)
		s.used[w.queue.name] = max(s.used[w.queue.name], w.queue.place)
	}
	delete(s.of[w.queue.person], w)
	if len(s.of[w.queue.person]) == 0 {
		delete(s.of, w.queue.person)
	}
	delete(s.wide, w)
	close(w.done)
}

// reached is how far this server has read the log.
func (s *Service) reached() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.place
}

// What to do for a request.
type next int

const (
	wait    next = iota // for the waiter
	readLog             // memory doesn't have all that it may need
	recheck             // its access may have changed
)

// enter lets a request for a queue wait, if memory shows that there is nothing for it
// yet. asked is how far the log was known before its access was checked. All of that
// happens at one moment, so nothing comes between.
func (s *Service) enter(q *queue, after, asked int64) (*waiter, next) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if asked < s.from {
		return nil, recheck
	}
	for _, e := range s.after(asked) {
		if e.kind == "access" && q.concerned(e) {
			return nil, recheck
		}
	}
	if after < s.from {
		return nil, readLog
	}
	for _, e := range s.after(after) {
		// After a change, memory may be wrong about who gets the events before it.
		if q.concerned(e) && (e.kind == "access" || q.wants(e, after) != no) {
			return nil, readLog
		}
	}
	w := &waiter{queue: q, after: after, done: make(chan struct{})}
	if old := s.waiting[q.name]; old != nil {
		s.end(old, replaced)
	}
	s.waiting[q.name] = w
	if s.of[q.person] == nil {
		s.of[q.person] = map[*waiter]bool{}
	}
	s.of[q.person][w] = true
	if q.wide {
		s.wide[w] = true
	}
	if s.stopped {
		s.end(w, stopping)
	}
	return w, wait
}

// after returns the events in memory after a place. The caller holds the lock.
func (s *Service) after(place int64) []*event {
	return s.recent[sort.Search(len(s.recent), func(i int) bool { return s.recent[i].place > place }):]
}

// leave stops waiting, and says how far the request has seen everything. What it has
// found by then stays in w.
func (s *Service) leave(w *waiter) (reached int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !w.over {
		s.end(w, found)
	}
	return max(s.place, w.after)
}

// patience is how long a request waits before it gets a heartbeat. Proxies end
// connections that are quiet for a minute, and not all should come back at once.
var patience = func() time.Duration { return 45*time.Second + rand.N(10*time.Second) }

// Wishes are what a program wants to have in its state.
type Wishes struct {
	SlimPresence bool
	PresenceDays *int64
	Archived     bool // archived channels too
	Subscribers  bool // who is in which channel
	Deactivated  bool // groups that are turned off too
	EmptyTopic   bool // the topic without a name
	Messages     bool // what is there with new messages: it registers for both
	Templates    bool // it knows linkifiers with a URL template
	Unset        bool // it knows that a setting for one channel can have no value
}

// State reads something for a program that registers, as it is in tx.
type State func(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, w Wishes, state map[string]any) error

// State adds what programs read under a name.
func (s *Service) State(name string, read State) {
	if s.states == nil {
		s.states = map[string]State{}
	}
	s.states[name] = read
}

func guest(role auth.Role) bool { return role == auth.Guest }

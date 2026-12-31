package notifications

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/mail"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
)

// largest is how many bytes of an email are read. Its text is near the beginning, but
// a file can come first.
const largest = 25 << 20

// Mailbox is where answers arrive, from the environment.
type Mailbox struct {
	// Address gets the answers. Each has a token of its own, instead of a star in the
	// address, or else behind a plus sign.
	Address string
	// Addr is the host and port of the IMAP server.
	Addr, Username, Password string
	// TLS is empty, or off for a server on a private network.
	TLS string

	before, after string // what stands around the token
	state         *reading
}

// reading is what one server remembers about the mailbox while it runs.
type reading struct {
	validity uint32 // the numbers of emails mean something else after it changes
	ignored  map[uint32]bool
	failed   map[uint32]failure
}

type failure struct {
	until time.Time
	wait  time.Duration
}

// ReadMailbox checks the settings. It's nil if there are none.
func ReadMailbox(m Mailbox) (*Mailbox, error) {
	if m == (Mailbox{}) {
		return nil, nil
	}
	if m.Address == "" || m.Addr == "" || m.Username == "" || m.Password == "" {
		return nil, errors.New("for answers by email, set WHISPERWELL_REPLY_ADDRESS, WHISPERWELL_IMAP_ADDR, WHISPERWELL_IMAP_USERNAME and WHISPERWELL_IMAP_PASSWORD, or none of them")
	}
	if host, port, err := net.SplitHostPort(m.Addr); err != nil || host == "" || port == "" {
		return nil, errors.New("WHISPERWELL_IMAP_ADDR must be a host and port, such as imap.example.com:993")
	}
	if m.TLS != "" && m.TLS != "off" {
		return nil, errors.New("WHISPERWELL_IMAP_TLS must be empty or off")
	}
	pattern := m.Address
	if !strings.Contains(pattern, "*") {
		pattern = strings.Replace(pattern, "@", "+*@", 1)
	}
	m.before, m.after, _ = strings.Cut(pattern, "*")
	if a, err := mail.ParseAddress(m.with("abc")); err != nil || a.Address != m.with("abc") || strings.Contains(m.after, "*") || strings.Contains(m.before, "@") {
		return nil, errors.New("WHISPERWELL_REPLY_ADDRESS must be an email address, such as whisperwell@example.com or *@answers.example.com")
	}
	m.state = &reading{}
	return &m, nil
}

func (m *Mailbox) with(token string) string { return m.before + token + m.after }

// token is what an address has in the place of the star, or nothing.
func (m *Mailbox) token(address string) string {
	address = strings.ToLower(address)
	rest, one := strings.CutPrefix(address, strings.ToLower(m.before))
	rest, two := strings.CutSuffix(rest, strings.ToLower(m.after))
	if !one || !two || !isToken.MatchString(rest) {
		return ""
	}
	return rest
}

// RunMailbox reads answers until ctx ends. Of several servers, one does.
func (s *Service) RunMailbox(ctx context.Context) {
	if s.Mailbox == nil || s.Mail == nil {
		return
	}
	wait := 30 * time.Second
	for ctx.Err() == nil {
		err := s.ReadMailboxOnce(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("read answers by email", "error", err)
		}
		// A server that refuses us isn't asked all the time.
		if wait = min(wait*2, 10*time.Minute); err == nil {
			wait = 30 * time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// ReadMailboxOnce handles the answers that nobody has seen.
func (s *Service) ReadMailboxOnce(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	held, err := s.DB.Acquire(ctx)
	if err != nil {
		return err
	}
	// The mailbox can be slow, so this takes no connection from others.
	lock := held.Hijack()
	defer func() {
		ending, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = lock.Close(ending)
	}()
	var mine bool
	if err := lock.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtext('answers by email'))").Scan(&mine); err != nil || !mine {
		return err
	}
	defer func() {
		ending, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = lock.Exec(ending, "SELECT pg_advisory_unlock(hashtext('answers by email'))") // or closing does it
	}()

	box := s.Mailbox
	dialer := &net.Dialer{Timeout: 20 * time.Second}
	var c *client.Client
	if box.TLS == "off" {
		c, err = client.DialWithDialer(dialer, box.Addr)
	} else {
		host, _, _ := net.SplitHostPort(box.Addr)
		c, err = client.DialWithDialerTLS(dialer, box.Addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	}
	if err != nil {
		return fmt.Errorf("connect to the mailbox: %w", err)
	}
	c.Timeout = time.Minute
	c.ErrorLog = quiet{}
	defer func() { _ = c.Terminate() }()
	stop := context.AfterFunc(ctx, func() { _ = c.Terminate() })
	defer stop()
	if err := c.Login(box.Username, box.Password); err != nil {
		return fmt.Errorf("sign in to the mailbox: %w", err)
	}
	inbox, err := c.Select("INBOX", false)
	if err != nil {
		return fmt.Errorf("open the mailbox: %w", err)
	}
	state := box.state
	if state.ignored == nil || state.validity != inbox.UidValidity {
		*state = reading{validity: inbox.UidValidity, ignored: map[uint32]bool{}, failed: map[uint32]failure{}}
	}
	// Other emails in it stay as they are.
	fixed := box.before
	if fixed == "" {
		fixed = box.after
	}
	var search *imap.SearchCriteria
	for _, name := range addressed {
		one := imap.NewSearchCriteria()
		one.Header.Add(name, fixed)
		if search != nil {
			either := imap.NewSearchCriteria()
			either.Or = [][2]*imap.SearchCriteria{{search, one}}
			one = either
		}
		search = one
	}
	search.WithoutFlags = []string{imap.SeenFlag, imap.DeletedFlag}
	found, err := c.UidSearch(search)
	if err != nil {
		return fmt.Errorf("search the mailbox: %w", err)
	}
	for _, uid := range found {
		before := state.failed[uid]
		if state.ignored[uid] || time.Now().Before(before.until) {
			continue
		}
		err := s.readOne(ctx, c, uid)
		if err == nil {
			delete(state.failed, uid)
			continue
		}
		select {
		case <-c.LoggedOut():
			return err // it isn't about this email
		default:
		}
		if ctx.Err() != nil {
			return err
		}
		// The others don't wait for this one.
		slog.Error("read an answer by email", "error", err)
		state.failed[uid] = failure{until: time.Now().Add(before.wait), wait: min(before.wait*2+time.Minute, time.Hour)}
	}
	return nil
}

func (s *Service) readOne(ctx context.Context, c *client.Client, uid uint32) error {
	// The search finds any address that looks a bit like ours.
	header := &imap.BodySectionName{BodyPartName: imap.BodyPartName{Specifier: imap.HeaderSpecifier}, Peek: true}
	top, err := fetch(c, uid, header)
	if err != nil || top == nil {
		return err
	}
	if m, err := mail.ReadMessage(top); err != nil || s.Mailbox.tokenIn(m.Header) == "" {
		s.Mailbox.state.ignored[uid] = true
		return nil
	}
	body, err := fetch(c, uid, &imap.BodySectionName{Peek: true, Partial: []int{0, largest}})
	if err != nil || body == nil {
		return err
	}
	done, err := s.answer(ctx, &whole{from: body}, fmt.Sprint(s.Mailbox.state.validity, " ", uid))
	if err != nil {
		return err // it stays as it is, for the next time
	}
	flags := []any{imap.SeenFlag}
	if done {
		flags = append(flags, imap.DeletedFlag)
	}
	one := new(imap.SeqSet)
	one.AddNum(uid)
	if err := c.UidStore(one, imap.FormatFlagsOp(imap.AddFlags, true), flags, nil); err != nil {
		return fmt.Errorf("mark an answer as read: %w", err)
	}
	return nil
}

// fetch gets a part of an email, or nil if somebody deleted it.
func fetch(c *client.Client, uid uint32, section *imap.BodySectionName) (io.Reader, error) {
	one := new(imap.SeqSet)
	one.AddNum(uid)
	got := make(chan *imap.Message, 1)
	if err := c.UidFetch(one, []imap.FetchItem{section.FetchItem()}, got); err != nil {
		return nil, fmt.Errorf("fetch an answer: %w", err)
	}
	m := <-got
	if m == nil {
		return nil, nil
	}
	if body := m.GetBody(section); body != nil {
		return body, nil
	}
	return nil, errors.New("the mailbox gave an email without its text")
}

// whole reads an email, and fails at the end if there was more than we fetched.
type whole struct {
	from io.Reader
	size int
}

func (w *whole) Read(p []byte) (int, error) {
	n, err := w.from.Read(p)
	if w.size += n; err == io.EOF && w.size >= largest {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// quiet drops what the library would log, as it can quote emails.
type quiet struct{}

func (quiet) Printf(string, ...any) {}
func (quiet) Println(...any)        {}

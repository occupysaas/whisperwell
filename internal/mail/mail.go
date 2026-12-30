// Package mail writes emails in the reader's language and hands them to an
// SMTP server.
package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"time"
)

// Config is the SMTP server, from the environment.
type Config struct {
	// Addr is a host and port. Without it there are no emails.
	Addr               string
	Username, Password string
	// From is an address, or a name and address.
	From string
	// TLS is empty, or off for a server that can't use it.
	TLS string
	// OAuth, when any of its settings is there, signs in to the mail server
	// with a token from a token endpoint instead of a password.
	OAuth OAuth
}

// set says whether any setting is there, for the message about WHISPERWELL_SMTP_ADDR.
func (c Config) set() bool {
	return c.Addr != "" || c.Username != "" || c.Password != "" || c.From != "" || c.TLS != "" || c.OAuth.set()
}

// Sender sends emails. A nil Sender means that email isn't set up.
type Sender struct {
	config Config
	from   *mail.Address
	server string // the SMTP server's name
	host   string // this site's name
	tls    *tls.Config
	tokens *tokens // nil without OAuth
}

var (
	// ErrRefused means that the server won't take this message, now or later.
	ErrRefused = errors.New("refused")
	// ErrLater means that the server won't take this message now, but others.
	ErrLater = errors.New("not now")
	// ErrUnsure means that the message may have been sent.
	ErrUnsure = errors.New("the connection ended before the server answered")
)

const timeout = 30 * time.Second

// New checks the settings. It returns nil if email isn't set up.
func New(c Config, site string) (*Sender, error) {
	if c.Addr == "" {
		if c.set() {
			return nil, errors.New("set WHISPERWELL_SMTP_ADDR to a host and port, such as smtp.example.com:587")
		}
		return nil, nil
	}
	host, port, err := net.SplitHostPort(c.Addr)
	if err != nil || host == "" || port == "" {
		return nil, errors.New("WHISPERWELL_SMTP_ADDR must be a host and port, such as smtp.example.com:587")
	}
	from, err := mail.ParseAddress(c.From)
	if err != nil {
		return nil, errors.New("WHISPERWELL_SMTP_FROM must be an email address, such as Whisperwell <whisperwell@example.com>")
	}
	if c.OAuth.set() {
		if err := checkOAuth(c); err != nil {
			return nil, err
		}
	} else if (c.Username == "") != (c.Password == "") {
		return nil, errors.New("set both WHISPERWELL_SMTP_USERNAME and WHISPERWELL_SMTP_PASSWORD, or neither")
	}
	if c.TLS != "" && c.TLS != "off" {
		return nil, errors.New("WHISPERWELL_SMTP_TLS must be empty or off")
	}
	u, err := url.Parse(site)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("email needs WHISPERWELL_URL, because messages link to the site")
	}
	s := &Sender{config: c, from: from, server: host, host: u.Hostname(), tls: &tls.Config{ServerName: host}}
	if c.OAuth.set() {
		s.tokens = newTokens(c.OAuth)
	}
	return s, nil
}

// SignIn says how the sender signs in to the mail server: none, password or oauth.
func (s *Sender) SignIn() string {
	switch {
	case s.tokens != nil:
		return "oauth"
	case s.config.Username != "":
		return "password"
	default:
		return "none"
	}
}

// Server is the host and port of the SMTP server.
func (s *Sender) Server() string { return s.config.Addr }

// From is who the emails are from.
func (s *Sender) From() string {
	if s.from.Name == "" {
		return s.from.Address
	}
	return s.from.Name + " <" + s.from.Address + ">"
}

// Send returns when the server has taken the message or something went wrong.
func (s *Sender) Send(ctx context.Context, m Message) error {
	data, err := s.build(m, time.Now())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err = s.deliver(ctx, m.To, data, false)
	if errors.Is(err, errTokenRefused) {
		// The mail server refused the token: ask the endpoint for a fresh one
		// and try this message's sign-in once more.
		err = s.deliver(ctx, m.To, data, true)
		if errors.Is(err, errTokenRefused) {
			return fmt.Errorf("%w: %w", ErrLater, err)
		}
	}
	return err
}

// deliver sends one message over one connection. fresh asks for a new access
// token even if the one kept hasn't ended.
func (s *Sender) deliver(ctx context.Context, to string, data []byte, fresh bool) error {
	var dialer net.Dialer
	raw, err := dialer.DialContext(ctx, "tcp", s.config.Addr)
	if err != nil {
		return err
	}
	defer func() { _ = raw.Close() }()
	// Ends every wait below as well.
	defer context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })()

	_, port, _ := net.SplitHostPort(s.config.Addr)
	direct := port == "465" && s.config.TLS == ""
	conn := raw
	if direct {
		conn = tls.Client(raw, s.tls)
	}
	c, err := smtp.NewClient(conn, s.server)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello(s.host); err != nil {
		return err
	}
	if !direct && s.config.TLS == "" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the server doesn't offer TLS")
		}
		if err := c.StartTLS(s.tls); err != nil {
			return err
		}
	}
	if s.tokens != nil {
		if err := s.signIn(ctx, c, fresh); err != nil {
			return err
		}
	} else if s.config.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.config.Username, s.config.Password, s.server)); err != nil {
			return err
		}
	}
	if err := c.Mail(s.from.Address); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return refused(err)
	}
	w, err := c.Data()
	if err != nil {
		return refused(err)
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		var answer *textproto.Error
		if !errors.As(err, &answer) {
			return fmt.Errorf("%w: %w", ErrUnsure, err)
		}
		return refused(err)
	}
	_ = c.Quit() // the server has the message already
	return nil
}

// signIn sends the access token to the mail server with OAUTHBEARER. A refusal
// of the token is errTokenRefused, so that Send can try once with a fresh one.
func (s *Sender) signIn(ctx context.Context, c *smtp.Client, fresh bool) error {
	var token string
	var err error
	if fresh {
		token, err = s.tokens.Fresh(ctx)
	} else {
		token, err = s.tokens.Token(ctx)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrLater, err)
	}
	err = c.Auth(&oauthSignIn{user: s.config.Username, token: token})
	if err == nil {
		return nil
	}
	var answer *textproto.Error
	if errors.As(err, &answer) {
		return fmt.Errorf("%w: %w", errTokenRefused, err)
	}
	return err
}

// refused is for answers about one message or its recipient.
func refused(err error) error {
	var answer *textproto.Error
	switch {
	case !errors.As(err, &answer) || answer.Code == 421: // it is closing down
		return err
	case answer.Code >= 500:
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return fmt.Errorf("%w: %w", ErrLater, err)
}

// Package mailtest is a small SMTP server for tests.
package mailtest

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Message is what the server got.
type Message struct{ From, To, Data string }

// Server accepts every message until Answer says otherwise.
type Server struct {
	Addr string

	mu        sync.Mutex
	messages  []Message
	answers   map[string]string
	authMech  string
	authUser  string
	authCodes []string
}

// OAuth makes the server offer OAUTHBEARER and accept these access tokens for
// one mailbox, as RFC 7628 describes.
func (s *Server) OAuth(user string, tokens ...string) {
	s.auth("OAUTHBEARER", user, tokens)
}

// XOAUTH2 makes the server offer only XOAUTH2, as Google's and Microsoft's
// developer documentation describes it, and accept these access tokens.
func (s *Server) XOAUTH2(user string, tokens ...string) {
	s.auth("XOAUTH2", user, tokens)
}

func (s *Server) auth(mech, user string, tokens []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authMech, s.authUser, s.authCodes = mech, user, tokens
}

func (s *Server) oauth() (mech, user string, tokens []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authMech, s.authUser, s.authCodes
}

// New starts a server that ends with the test.
func New(t *testing.T) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Addr: ln.Addr().String(), answers: map[string]string{}}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

// Messages returns what arrived so far.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.messages)
}

// Read returns a message's header and its text and HTML.
func Read(t *testing.T, raw string) (header mail.Header, text, page string) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	parts, bodies := multipart.NewReader(m.Body, params["boundary"]), []string{}
	for {
		p, err := parts.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(quotedprintable.NewReader(p))
		if err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, strings.ReplaceAll(string(body), "\r\n", "\n"))
	}
	if len(bodies) != 2 {
		t.Fatalf("%d parts, want text and HTML", len(bodies))
	}
	return m.Header, bodies[0], bodies[1]
}

// Answer changes the answer to a command, such as RCPT, or to the end of a
// message, which is a dot. An empty answer hangs up, and "ok" is the usual one.
func (s *Server) Answer(command, answer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if answer == "ok" {
		delete(s.answers, command)
	} else {
		s.answers[command] = answer
	}
}

// authCommand answers an AUTH command with the token that the server was told
// to accept. A wrong token gets the mechanism's error challenge first, then the
// refusal.
func (s *Server) authCommand(args string, conn *textproto.Conn) bool {
	wanted, user, tokens := s.oauth()
	mech, given, _ := strings.Cut(strings.TrimSpace(args), " ")
	if !strings.EqualFold(mech, wanted) {
		return conn.PrintfLine("504 5.5.4 Unrecognized authentication type") == nil
	}
	if strings.TrimSpace(given) == "" {
		if conn.PrintfLine("334 ") != nil {
			return false
		}
		line, err := conn.ReadLine()
		if err != nil {
			return false
		}
		given = line
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(given))
	if err == nil && accepts(wanted, raw, user, tokens) {
		return conn.PrintfLine("235 2.7.0 Authentication successful") == nil
	}
	said := "invalid_token\x01"
	if wanted == "XOAUTH2" {
		said = `{"error":"invalid_token"}`
	}
	if conn.PrintfLine("334 %s", base64.StdEncoding.EncodeToString([]byte(said))) != nil {
		return false
	}
	// The client's answer to the challenge: a single \x01 for OAUTHBEARER, an
	// empty message for XOAUTH2.
	if _, err := conn.ReadLine(); err != nil {
		return false
	}
	return conn.PrintfLine("535 5.7.8 Authentication failed") == nil
}

// accepts checks the client's first message: for OAUTHBEARER a gs2 header
// naming the mailbox, then kvpairs, one of which must be a token the server
// accepts; for XOAUTH2 the user and the token between the separators.
func accepts(mech string, raw []byte, user string, tokens []string) bool {
	if mech == "XOAUTH2" {
		prefix, suffix := "user="+user+"\x01auth=Bearer ", "\x01\x01"
		if len(raw) < len(prefix)+len(suffix) || string(raw[:len(prefix)]) != prefix || string(raw[len(raw)-len(suffix):]) != suffix {
			return false
		}
		return slices.Contains(tokens, string(raw[len(prefix):len(raw)-len(suffix)]))
	}
	header, rest, ok := strings.Cut(string(raw), "\x01")
	if !ok || header != "n,a="+user+"," {
		return false
	}
	for _, pair := range strings.Split(rest, "\x01") {
		if token, found := strings.CutPrefix(pair, "auth=Bearer "); found && slices.Contains(tokens, token) {
			return true
		}
	}
	return false
}

func (s *Server) serve(raw net.Conn) {
	conn := textproto.NewConn(raw)
	defer func() { _ = conn.Close() }()
	var m Message
	reply := func(command, usual string) bool {
		s.mu.Lock()
		answer, changed := s.answers[command]
		if !changed {
			answer = usual
		}
		if command == "." && answer != "" && answer[0] == '2' {
			s.messages = append(s.messages, m)
		}
		s.mu.Unlock()
		return answer != "" && conn.PrintfLine("%s", answer) == nil
	}
	address := func(line string) string {
		_, rest, _ := strings.Cut(line, "<")
		inside, _, _ := strings.Cut(rest, ">")
		return inside
	}
	if !reply("connect", "220 ready") {
		return
	}
	for {
		line, err := conn.ReadLine()
		if err != nil {
			return
		}
		command, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		command = strings.ToUpper(command)
		if command == "AUTH" {
			if !s.authCommand(rest, conn) {
				return
			}
			continue
		}
		usual := "250 ok"
		switch command {
		case "MAIL":
			m = Message{From: address(line)}
		case "RCPT":
			m.To = address(line)
		case "DATA":
			usual = "354 go on"
		case "QUIT":
			usual = "221 bye"
		case "EHLO":
			if mech, _, _ := s.oauth(); mech != "" {
				usual = "250-localhost\r\n250 AUTH " + mech
			}
		}
		if !reply(command, usual) || command == "QUIT" {
			return
		}
		s.mu.Lock()
		_, refused := s.answers[command]
		s.mu.Unlock()
		if command == "DATA" && !refused {
			lines, err := conn.ReadDotLines()
			if err != nil {
				return
			}
			m.Data = strings.Join(lines, "\r\n") + "\r\n"
			if !reply(".", "250 taken") {
				return
			}
		}
	}
}

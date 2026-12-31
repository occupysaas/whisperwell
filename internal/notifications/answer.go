// Adapted from Zulip: zerver/lib/email_mirror.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. An answer has to come from the person's own
// address, and the person hears when it wasn't sent.

package notifications

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	ours "github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

var isToken = regexp.MustCompile(`^[a-z2-7]{26}$`)

var above = ours.Phrase{Key: "email.above"}

// replyTo makes an address for answers about a message.
func (s *Service) replyTo(ctx context.Context, person, message int64) (string, error) {
	token := strings.ToLower(rand.Text())
	hash := sha256.Sum256([]byte(token))
	_, err := s.DB.Exec(ctx, "INSERT INTO reply_addresses (token_hash, user_id, message_id) VALUES ($1, $2, $3)", hash[:], person, message)
	return s.Mailbox.with(token), err
}

// automatic says whether a program wrote an email by itself, such as during a holiday.
func automatic(h mail.Header) bool {
	kind := strings.ToLower(strings.TrimSpace(h.Get("Auto-Submitted")))
	switch strings.ToLower(strings.TrimSpace(h.Get("Precedence"))) {
	case "bulk", "junk", "list", "auto_reply":
		return true
	}
	return kind != "" && kind != "no" || h.Get("X-Autoreply") != "" || h.Get("X-Autorespond") != "" || h.Get("List-Id") != "" || strings.TrimSpace(h.Get("Return-Path")) == "<>"
}

// answer writes an email's text in the conversation that it answers to. done says that
// the email isn't needed any more. With an error it's read again later.
func (s *Service) answer(ctx context.Context, raw io.Reader) (done bool, err error) {
	m, err := mail.ReadMessage(raw)
	if err != nil {
		slog.Info("an answer by email can't be read")
		return false, nil
	}
	token := ""
	for _, name := range []string{"Delivered-To", "X-Original-To", "Envelope-To", "To", "Cc"} {
		for _, value := range m.Header[name] {
			list, _ := mail.ParseAddressList(value)
			for _, a := range list {
				if token == "" {
					token = s.Mailbox.token(a.Address)
				}
			}
		}
	}
	if token == "" || automatic(m.Header) {
		return false, nil
	}
	hash := sha256.Sum256([]byte(token))
	var person int64
	var about *int64
	var address string
	err = s.DB.QueryRow(ctx, "SELECT user_id, message_id, email::text FROM reply_addresses JOIN users USING (user_id) WHERE token_hash = $1 AND active", hash[:]).Scan(&person, &about, &address)
	if errors.Is(err, pgx.ErrNoRows) {
		slog.Info("an answer by email came to an address that doesn't work any more")
		return false, nil
	}
	if err != nil {
		return false, err
	}

	problem := ""
	from, err := mail.ParseAddressList(m.Header.Get("From"))
	text, readError := readAnswer(m, ours.Marks(above))
	switch {
	case err != nil || len(from) != 1 || !strings.EqualFold(from[0].Address, address):
		problem = "notice.answerAddress"
	case about == nil || readError != nil || text.text == "" || utf8.RuneCountInString(text.text) > markup.MaxContent:
		problem = "notice.answerFailed"
	}
	// Some mailboxes show an email again after it was deleted.
	id := sha256.Sum256([]byte(token + " " + m.Header.Get("Message-Id") + " " + text.text))
	first := func(tx pgx.Tx) (bool, error) {
		tag, err := tx.Exec(ctx, "INSERT INTO answered_emails (email_hash) VALUES ($1) ON CONFLICT DO NOTHING", id[:])
		return tag.RowsAffected() == 1, err
	}
	if problem == "" {
		err = s.Messages.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
			if ok, err := first(tx); err != nil || !ok {
				return err
			}
			return s.Messages.Answer(ctx, tx, person, *about, s.Site, "Email", text.text)
		})
		var refused *zulipapi.Error
		switch {
		case errors.As(err, &refused):
			problem = "notice.answerFailed"
		case err != nil:
			return false, err
		case text.files:
			problem = "notice.answerFiles"
			id = sha256.Sum256(append(id[:], "files"...))
		}
	}
	if problem != "" {
		err = s.Messages.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
			// The bot's messages need it, and it comes before other locks.
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('account administration'))"); err != nil {
				return err
			}
			if ok, err := first(tx); err != nil || !ok {
				return err
			}
			return notices.Answer(ctx, tx, person, problem)
		})
		if err != nil {
			return false, err
		}
	}
	// What wasn't sent stays in the mailbox.
	return problem == "" || problem == "notice.answerFiles", nil
}

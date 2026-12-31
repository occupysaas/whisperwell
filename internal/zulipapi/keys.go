// Adapted from Zulip: zerver/views/auth.py and zerver/views/user_settings.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: each program gets its own key.

package zulipapi

import (
	"net/mail"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

func (a *API) Keys() {
	a.Handle("fetch-api-key", func(c *Call) (any, error) {
		if c.User.ID != 0 {
			// The browser already knows which account it is.
			c.values["username"] = c.User.Email
		}
		var in api.FetchApiKeyFormdataBody
		if err := c.Read(&in); err != nil {
			return nil, err
		}
		email := strings.TrimSpace(in.Username)
		if address, err := mail.ParseAddress(email); err != nil || address.Address != email {
			return nil, Fail("Enter a valid email address.")
		}
		u, key, err := a.Auth.FetchKey(c.Writer, c.Request, email, in.Password, c.Client(), c.User)
		if err == auth.ErrPassword {
			return nil, &Error{Status: 401, Code: "AUTHENTICATION_FAILED", Message: "Your username or password is incorrect"}
		}
		if e, ok := err.(*httpapi.Error); ok {
			switch e.Status {
			case 403:
				return nil, &Error{Status: 401, Code: "PASSWORD_AUTH_DISABLED", Message: "Password authentication is disabled in this organization"}
			case 401:
				return nil, c.SignedOut()
			}
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"api_key": key, "email": u.Email, "user_id": u.ID}, nil
	})
	a.Handle("regenerate-api-key", func(c *Call) (any, error) {
		key, err := a.Auth.ReplaceKey(c.Request.Context(), c.User, func(tx pgx.Tx) error {
			if c.User.BotType == 0 || a.BotKey == nil {
				return nil
			}
			return a.BotKey(c.Request.Context(), tx, c.User, c.User)
		})
		if e, ok := err.(*httpapi.Error); ok && e.Status == 401 {
			return nil, c.SignedOut()
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"api_key": key}, nil
	})
}

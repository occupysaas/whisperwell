// Adapted from Zulip: zerver/lib/mobile_auth_otp.py and zerver/views/auth.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: issue a key for this phone.

package auth

import (
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/audit"
)

func validPad(pad string) bool {
	if len(pad) != 64 {
		return false
	}
	_, err := hex.DecodeString(pad)
	return err == nil
}

func (o *openID) finishPhone(w http.ResponseWriter, r *http.Request, pad string, login providerLogin, identify func(pgx.Tx) (int64, time.Duration, error)) error {
	ctx := r.Context()
	key := newKey(true)
	var email string
	var id int64
	err := o.accounts.Begin(ctx, func(tx pgx.Tx) error {
		if err := audit.Record(ctx, tx, 0, "provider"); err != nil {
			return err
		}
		var life time.Duration
		var err error
		id, life, err = identify(tx)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT email FROM users WHERE user_id = $1 AND active", id).Scan(&email); err != nil {
			return err
		}
		return saveProgram(ctx, tx, id, "ZulipMobile", key, login, life == groupSessionLife)
	})
	if err != nil {
		return err
	}
	encrypted, _ := hex.DecodeString(pad)
	for i := range encrypted {
		encrypted[i] ^= key[i]
	}
	params := url.Values{
		"otp_encrypted_api_key": {hex.EncodeToString(encrypted)},
		"email":                 {email},
		"user_id":               {strconv.FormatInt(id, 10)},
		"realm":                 {o.origin},
	}
	w.Header().Set("Location", "zulip://login?"+params.Encode())
	w.WriteHeader(http.StatusFound)
	return nil
}

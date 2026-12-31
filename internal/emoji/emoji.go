// Adapted from Zulip: zerver/lib/emoji.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: Go and PostgreSQL.

// Package emoji knows which emoji people can choose, the organization's own too.
package emoji

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Find returns the code and the type of the emoji with a name.
func Find(ctx context.Context, tx pgx.Tx, name string) (string, string, error) {
	if strings.ContainsRune(name, 0) {
		return "", "", zulipapi.Fail("Invalid emoji name.")
	}
	var code string
	err := tx.QueryRow(ctx, "SELECT emoji_id::text FROM realm_emoji WHERE name = $1 AND NOT deactivated", name).Scan(&code)
	if !errors.Is(err, pgx.ErrNoRows) {
		return code, "realm_emoji", err
	}
	if name == "zulip" {
		return name, "zulip_extra_emoji", nil
	}
	if code = markup.EmojiCode(name); code != "" {
		return code, "unicode_emoji", nil
	}
	return "", "", zulipapi.Fail("Emoji '" + name + "' does not exist")
}

// Check refuses an emoji whose name, code and type don't belong together, or that was turned off.
func Check(ctx context.Context, tx pgx.Tx, name, code, kind string) error {
	switch kind {
	case "realm_emoji":
		id, err := strconv.ParseInt(code, 10, 64)
		if err != nil || strconv.FormatInt(id, 10) != code {
			return zulipapi.Fail("Invalid custom emoji.")
		}
		var now string
		var off bool
		err = tx.QueryRow(ctx, "SELECT name, deactivated FROM realm_emoji WHERE emoji_id = $1", id).Scan(&now, &off)
		if errors.Is(err, pgx.ErrNoRows) {
			return zulipapi.Fail("Invalid custom emoji.")
		}
		if err != nil {
			return err
		}
		if now != name {
			return zulipapi.Fail("Invalid custom emoji name.")
		}
		if off {
			return zulipapi.Fail("This custom emoji has been deactivated.")
		}
	case "unicode_emoji":
		if !markup.KnownEmojiCode(code) {
			return zulipapi.Fail("Invalid emoji code.")
		}
		if markup.EmojiCode(name) != code {
			return zulipapi.Fail("Invalid emoji name.")
		}
	case "zulip_extra_emoji":
		if code != "zulip" {
			return zulipapi.Fail("Invalid emoji code.")
		}
		if name != "zulip" {
			return zulipapi.Fail("Invalid emoji name.")
		}
	default:
		return zulipapi.Fail("Invalid emoji type.")
	}
	return nil
}

// Adapted from Zulip: zerver/lib/users.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Nobody has more than 100 bots.

package people

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const mostBots = 100

// MayHaveBot fails if someone may not make bots of a kind.
func MayHaveBot(ctx context.Context, tx pgx.Tx, person, kind int64) error {
	may, err := access.May(ctx, tx, person, access.CreateBots)
	if err == nil && !may && kind == auth.WebhookBot {
		may, err = access.May(ctx, tx, person, access.CreateWebhooks)
	}
	if err == nil && !may {
		err = zulipapi.Fail("Insufficient permission")
	}
	return err
}

// RoomForBot fails if someone has as many bots as one person can have. The caller holds
// the lock on the administration.
func RoomForBot(ctx context.Context, tx pgx.Tx, person int64) error {
	var n int
	err := tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE bot_owner_id = $1 AND active", person).Scan(&n)
	if err == nil && n >= mostBots {
		err = zulipapi.Fail(fmt.Sprintf("One person can have at most %d bots.", mostBots))
	}
	return err
}

// botReturns checks whether u may turn a bot on again.
func botReturns(ctx context.Context, tx pgx.Tx, u, bot auth.User) error {
	if u.BotType != 0 {
		// It could become the owner, and what limits the role of a bot is a person.
		return zulipapi.Fail("This endpoint does not accept bot requests.")
	}
	if err := MayHaveBot(ctx, tx, u.ID, bot.BotType); err != nil {
		return err
	}
	var used, owned bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE active AND display_name = $1), EXISTS (SELECT FROM users WHERE active AND user_id = $2)",
		bot.DisplayName, bot.BotOwner).Scan(&used, &owned); err != nil {
		return err
	}
	if used {
		return zulipapi.Fail(fmt.Sprintf(`There is already an active bot named "%s" in this organization. To reactivate this bot, you must rename or deactivate the other one first.`, bot.DisplayName))
	}
	owner := u.ID
	if owned {
		owner = bot.BotOwner
	}
	return RoomForBot(ctx, tx, owner)
}

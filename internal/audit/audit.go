// Package audit attributes administrative changes to the caller.
package audit

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Record enables the table-specific history writers for this transaction.
// Local settings disappear on rollback or commit, before the pool reuses
// the connection. user is 0 for a change that nobody signed in made.
func Record(ctx context.Context, tx pgx.Tx, user int64, origin string) error {
	_, err := tx.Exec(ctx, `SELECT set_config('whisperwell.actor', coalesce(nullif($1::bigint, 0)::text, ''), true),
		set_config('whisperwell.actor_name', coalesce((SELECT display_name FROM users WHERE user_id = $1), ''), true),
		set_config('whisperwell.origin', $2, true)`, user, origin)
	return err
}

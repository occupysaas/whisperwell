package messages

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

// Run deletes messages that are too old, once an hour, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := s.DeleteOld(ctx); err != nil && ctx.Err() == nil {
			slog.Error("old messages were not deleted", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// DeleteOld deletes the messages that are too old now. Each batch is a transaction of its
// own, so others wait only shortly. Several servers can do it at once.
func (s *Service) DeleteOld(ctx context.Context) error {
	var places []*int64
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT settle_retention()"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT channel_id FROM retention WHERE CASE WHEN starts_at <= clock_timestamp() THEN days ELSE before END IS NOT NULL ORDER BY channel_id")
		if err != nil {
			return err
		}
		places, err = pgx.CollectRows(rows, pgx.RowTo[*int64])
		return err
	})
	if err != nil {
		return err
	}
	const most = 500
	for _, place := range places {
		for deleted := most; deleted == most; {
			err := s.People.Auth.Begin(ctx, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, "SELECT delete_old($1, $2)", place, most).Scan(&deleted)
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// Routes adds what Zulip's API doesn't have: what owners ask before they change for how
// long messages are kept, and sending a scheduled message at once.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /whisperwell/1/retention", s.People.Auth.Require(s.retention))
	mux.HandleFunc("POST /whisperwell/1/scheduled/{scheduledId}/send", s.People.Auth.Require(s.sendScheduled))
}

func (s *Service) retention(w http.ResponseWriter, r *http.Request, u auth.User) error {
	if u.Role != auth.Owner {
		return httpapi.Fail(http.StatusForbidden, "Must be an organization owner")
	}
	var channel, days *int64
	for name, value := range map[string]**int64{"channel": &channel, "days": &days} {
		if text := r.URL.Query().Get(name); text != "" {
			n, err := strconv.ParseInt(text, 10, 32)
			if err != nil || n < 1 {
				return httpapi.Fail(http.StatusBadRequest, name+" has to be a number above 0.")
			}
			*value = &n
		}
	}
	var out api.Retention
	err := s.DB.QueryRow(r.Context(), "SELECT starts_at FROM retention WHERE channel_id IS NOT DISTINCT FROM $1 AND starts_at > now()", channel).Scan(&out.StartsAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if days != nil {
		// For the organization it's all that has no rule of its own.
		err = s.DB.QueryRow(r.Context(), `SELECT count(*) FROM messages m WHERE m.sent_at < expired_before($2) AND CASE WHEN $1::bigint IS NOT NULL THEN m.channel_id = $1
			ELSE m.conversation_id IS NOT NULL OR m.channel_id IN (SELECT channel_id FROM channels WHERE message_retention_days IS NULL) END`, channel, days).Scan(&out.Messages)
		if err != nil {
			return err
		}
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

package people

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

// StopRoutes adds the address in emails about missed messages that turns them off
// without signing in. Mail programs send it a POST. A GET shows the web app's page,
// because programs that check links open them too.
func (s *Service) StopRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /email/stop/{token}", httpapi.Handle(func(w http.ResponseWriter, r *http.Request) error {
		// What mail programs send for one click. A program that only tries addresses doesn't.
		if r.PostFormValue("List-Unsubscribe") != "One-Click" {
			return httpapi.Fail(http.StatusBadRequest, "Send List-Unsubscribe=One-Click.")
		}
		ctx := r.Context()
		err := s.Auth.Begin(ctx, func(tx pgx.Tx) error {
			var id int64
			if err := tx.QueryRow(ctx, "SELECT user_id FROM email_people WHERE token = $1", r.PathValue("token")).Scan(&id); err != nil {
				return err
			}
			// As when they save it themselves: accounts come before subscriptions.
			err := saveSettings(ctx, tx, []int64{id}, map[string]any{"enable_offline_email_notifications": false,
				"enable_followed_topic_email_notifications": false, "enable_stream_email_notifications": false}, false, false)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE subscriptions SET email_notifications = NULL WHERE user_id = $1 AND email_notifications", id)
			return err
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Fail(http.StatusNotFound, "This link doesn't work any more.")
		}
		if err == nil {
			w.WriteHeader(http.StatusNoContent)
		}
		return err
	}))
}

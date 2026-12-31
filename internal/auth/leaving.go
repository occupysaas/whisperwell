package auth

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

const logoutEvent = "http://schemas.openid.net/event/backchannel-logout"

type logoutNote struct {
	issuer, subject, sid, id string
	cutoff                   time.Time
}

func optionalText(claims map[string]any, key string) (string, bool) {
	value, present := claims[key]
	text, ok := value.(string)
	return text, !present || ok && text != "" && !strings.ContainsRune(text, 0)
}

func (p *provider) readLogout(ctx context.Context, raw string, received time.Time) *logoutNote {
	about, err := p.discover(ctx)
	if err != nil {
		return nil
	}
	token, err := about.logoutVerifier.Verify(ctx, raw)
	if err != nil || token.Issuer != p.Issuer {
		return nil
	}
	var claims map[string]any
	if token.Claims(&claims) != nil || claims["iss"] != p.Issuer || claims["aud"] == nil {
		return nil
	}
	if _, ok := claims["nonce"]; ok {
		return nil
	}
	if azp, ok := claims["azp"]; ok && azp != p.ClientID {
		return nil
	}
	events, _ := claims["events"].(map[string]any)
	if _, ok := events[logoutEvent].(map[string]any); !ok {
		return nil
	}
	id, _ := claims["jti"].(string)
	sub, validSub := optionalText(claims, "sub")
	sid, validSID := optionalText(claims, "sid")
	if id == "" || !validSub || !validSID || sub == "" && sid == "" {
		return nil
	}

	issued := token.IssuedAt
	if _, ok := claims["iat"].(float64); !ok || issued.Before(received.Add(-attemptLife)) || issued.After(received.Add(time.Minute)) {
		return nil
	}
	if exp, present := claims["exp"]; present {
		if _, ok := exp.(float64); !ok || !token.Expiry.After(received) || !token.Expiry.After(issued) {
			return nil
		}
	}
	if value, ok := claims["nbf"]; ok {
		nbf, number := value.(float64)
		if !number || nbf > float64(received.Add(time.Minute).Unix()) {
			return nil
		}
	}
	// A fast provider clock must never sign out someone who starts later.
	if issued.After(received) {
		issued = received
	}
	return &logoutNote{p.Issuer, sub, sid, id, issued}
}

func (o *openID) logout(w http.ResponseWriter, r *http.Request) error {
	received := time.Now()
	w.Header().Set("Cache-Control", "no-store")
	s := o.accounts
	network := s.network(r)
	// Count before discovery or a key refresh. There is no account to charge.
	attempt := trial{s: s, counters: []counter{count(maxSecrets, "logout", network)}}
	if err := s.take(w, r, attempt.counters, 0, network); err != nil {
		return err
	}
	id := r.PathValue("provider")
	var p *provider
	if id == "" {
		p = o.provider(mainProvider)
	} else if id != mainProvider {
		p = o.provider(id)
	}
	ctx := oidc.ClientContext(r.Context(), providerHTTP)
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var note *logoutNote
	if p != nil && r.ParseForm() == nil && len(r.PostForm["logout_token"]) == 1 && len(r.Form["logout_token"]) == 1 {
		note = p.readLogout(ctx, r.PostForm.Get("logout_token"), received)
	}
	if note == nil {
		slog.Warn("Invalid OpenID logout token")
		return httpapi.Fail(400, "Invalid logout token.")
	}
	if err := attempt.right(ctx); err != nil {
		return err
	}
	if err := s.Begin(ctx, func(tx pgx.Tx) error { return note.end(ctx, tx) }); err != nil {
		return err
	}
	w.WriteHeader(http.StatusOK)
	return nil
}

func (n *logoutNote) end(ctx context.Context, tx pgx.Tx) error {
	if err := lockAdministration(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM oidc_logouts WHERE received_at < clock_timestamp() - interval '15 minutes'"); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO oidc_logouts (issuer, note_hash, subject, sid, cutoff)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, n.issuer, hashSecret(n.id), n.subject, n.sid, n.cutoff)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	for _, table := range []string{"sessions", "api_tokens"} {
		_, err := tx.Exec(ctx, "DELETE FROM "+table+` WHERE issuer = $1 AND started_at < $2
			AND ($3 = '' OR subject = $3) AND ($4 = '' OR sid = $4)`, n.issuer, n.cutoff, n.subject, n.sid)
		if err != nil {
			return err
		}
	}
	return nil
}

// Hold the same lock through the insert. Either the note finds our new
// session or key, or we find the note before changing the account.
func (login providerLogin) checkLogout(ctx context.Context, tx pgx.Tx) error {
	if err := lockAdministration(ctx, tx); err != nil {
		return err
	}
	var ended bool
	err := tx.QueryRow(ctx, `SELECT $1::timestamptz + $2::interval <= clock_timestamp() OR EXISTS (
		SELECT FROM oidc_logouts WHERE issuer = $3 AND cutoff > $1
		AND (subject = '' OR subject = $4) AND (sid = '' OR sid = $5))`,
		login.started, attemptLife, login.issuer, login.subject, login.sid).Scan(&ended)
	if err == nil && ended {
		return errSignIn
	}
	return err
}

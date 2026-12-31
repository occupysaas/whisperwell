package auth

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"golang.org/x/oauth2"
)

func (o *openID) linkInfo(w http.ResponseWriter, r *http.Request, u User) error {
	var hash string
	var linked []string
	err := o.accounts.DB.QueryRow(r.Context(), `SELECT password_hash,
		ARRAY(SELECT issuer FROM oidc_links WHERE user_id = $1 ORDER BY issuer)
		FROM users WHERE user_id = $1`, u.ID).Scan(&hash, &linked)
	if err != nil {
		return err
	}
	out := api.SignInLinks{HasPassword: parsePassword(hash) != nil, Links: []api.SignInLink{}}
	for _, p := range o.providers {
		out.Links = append(out.Links, api.SignInLink{Id: p.ID, Name: p.Name, Linked: slices.Contains(linked, p.Issuer), Available: true})
	}
	// A link to a provider that is no longer set up only has its issuer left.
	for _, issuer := range linked {
		if !slices.Contains(o.issuers(), issuer) {
			out.Links = append(out.Links, api.SignInLink{Id: issuer, Name: issuer, Linked: true})
		}
	}
	httpapi.JSON(w, 200, out)
	return nil
}

var missingLink = httpapi.Fail(404, "The sign-in link was not found.")

// confirm locks the account and checks that the session still holds. If the
// account has a password that works, current must be it, and the answer is true.
// tx also keeps passwords from being turned on or off.
func confirm(ctx context.Context, tx pgx.Tx, id int64, session []byte, current *string) (bool, error) {
	err := passwordsAllowed(ctx, tx)
	if err != nil && err != errNoPasswords {
		return false, err
	}
	on := err == nil
	var hash string
	err = tx.QueryRow(ctx, "SELECT password_hash FROM users WHERE user_id = $1 AND active FOR UPDATE", id).Scan(&hash)
	if err == pgx.ErrNoRows {
		return false, errSignIn
	}
	if err != nil {
		return false, err
	}
	// Only now, because whoever ends sessions holds the account's lock.
	var valid bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM sessions WHERE user_id = $1 AND token_hash = $2 AND expires_at > now())", id, session).Scan(&valid); err != nil {
		return false, err
	}
	if !valid {
		return false, errSignIn
	}
	h := parsePassword(hash)
	if !on || h == nil {
		return false, nil
	}
	if current != nil && (*current == "" || len(*current) > 4000 || !h.matches(*current)) {
		return false, errCurrent
	}
	return true, nil
}

type linkRequest struct {
	Provider string `json:"provider"`
	Current  string `json:"current"`
}

// startLink answers with the provider's address. A provider that only knows
// someone's address can't add itself to an account that is in use, but whoever is
// signed in to both can. It is a POST, which other sites can't send.
func (o *openID) startLink(w http.ResponseWriter, r *http.Request, u User) error {
	w.Header().Set("Cache-Control", "no-store")
	body, err := httpapi.Read[linkRequest](w, r)
	if err != nil {
		return err
	}
	p := o.provider(body.Provider)
	if p == nil {
		return httpapi.Fail(404, "The sign-in provider was not found.")
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return errSignIn
	}
	ctx, session := r.Context(), hashSecret(cookie.Value)
	about, err := p.discover(oidc.ClientContext(ctx, providerHTTP))
	if err != nil {
		return httpapi.Fail(503, "The sign-in provider can't be reached.")
	}
	// The browser may be signed in there as someone else, so the provider asks.
	a := p.newAttempt(about, "", oauth2.SetAuthURLParam("prompt", "login"))
	err = o.accounts.change(w, r, u, body.Current, func(tx pgx.Tx) error {
		if _, err := confirm(ctx, tx, u.ID, session, &body.Current); err != nil {
			return err
		}
		var linked bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM oidc_links WHERE user_id = $1 AND issuer = $2)", u.ID, p.Issuer).Scan(&linked); err != nil {
			return err
		}
		if linked {
			return httpapi.Fail(409, "The account is already linked to this provider.")
		}
		_, err := tx.Exec(ctx, "INSERT INTO oidc_attempts (cookie_hash, expires_at, session_hash) VALUES ($1, $2, $3)",
			p.attemptHash(a.cookie), time.Now().Add(attemptLife), session)
		return err
	})
	if err != nil {
		return err
	}
	p.attemptCookie(w, a.cookie, int(attemptLife.Seconds()))
	httpapi.JSON(w, 200, map[string]string{"url": a.url})
	return nil
}

var errTaken = errors.New("taken")

// finishLink adds a link to the account of the session that asked for it, if the
// browser still has that session. The address doesn't matter: the person has just
// signed in to both.
func (o *openID) finishLink(w http.ResponseWriter, r *http.Request, session []byte, person *identity) error {
	ctx := r.Context()
	cookie, err := r.Cookie(cookieName)
	if err != nil || !bytes.Equal(hashSecret(cookie.Value), session) {
		return linkFailure(w, r, "expired", "another session")
	}
	err = pgx.BeginFunc(ctx, o.accounts.DB, func(tx pgx.Tx) error {
		if err := person.checkLogout(ctx, tx); err != nil {
			return err
		}
		var id int64
		err := tx.QueryRow(ctx, "SELECT user_id FROM sessions WHERE token_hash = $1", session).Scan(&id)
		if err == pgx.ErrNoRows {
			return errSignIn
		}
		if err != nil {
			return err
		}
		if _, err := confirm(ctx, tx, id, session, nil); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "INSERT INTO oidc_links (issuer, subject, user_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING", person.issuer, person.subject, id)
		if err != nil || tag.RowsAffected() == 1 {
			return err
		}
		// Someone has it already. That is fine if it is this account.
		var same bool
		err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM oidc_links WHERE issuer = $1 AND subject = $2 AND user_id = $3)", person.issuer, person.subject, id).Scan(&same)
		if err == nil && !same {
			return errTaken
		}
		return err
	})
	switch err {
	case nil:
		http.Redirect(w, r, "/account", http.StatusFound)
		return nil
	case errSignIn:
		return linkFailure(w, r, "expired", "the session ended")
	case errTaken:
		return linkFailure(w, r, "taken", "the identity or the account has another link")
	default:
		return linkFailure(w, r, "unavailable", "saving link")
	}
}

func (o *openID) unlink(w http.ResponseWriter, r *http.Request, u User) error {
	body, err := httpapi.Read[linkRequest](w, r)
	if err != nil {
		return err
	}
	// Links to a former provider go by their issuer, which is never an ID.
	issuer := body.Provider
	if p := o.provider(body.Provider); p != nil {
		issuer = p.Issuer
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return errSignIn
	}
	ctx, id := r.Context(), u.ID
	keep := hashSecret(cookie.Value)
	err = o.accounts.change(w, r, u, body.Current, func(tx pgx.Tx) error {
		password, err := confirm(ctx, tx, id, keep, &body.Current)
		if err != nil {
			return err
		}
		if !password {
			// Another link that works must be left. It also keeps the account from
			// being linked by its address again, which the password check is for.
			var another bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM oidc_links WHERE user_id = $1 AND issuer <> $2 AND issuer = ANY($3))", id, issuer, o.issuers()).Scan(&another); err != nil {
				return err
			}
			if !another {
				if err := passwordsAllowed(ctx, tx); err != nil {
					return err
				}
				return httpapi.Fail(409, "Set a password before removing the link.")
			}
		}
		tag, err := tx.Exec(ctx, "DELETE FROM oidc_links WHERE user_id = $1 AND issuer = $2", id, issuer)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return missingLink
		}
		return endSessions(ctx, tx, id, keep)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) OIDCAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("DELETE /whisperwell/1/people/{userId}/oidc-link", s.Require(signedInOnly(s.unlinkPerson)))
}

// unlinkPerson removes all links of someone else, also those to a former provider.
func (s *Service) unlinkPerson(w http.ResponseWriter, r *http.Request, u User) error {
	ctx, id := r.Context(), httpapi.ID(r, "userId")
	if id == u.ID {
		return httpapi.Fail(403, "Use your account page to remove your own link.")
	}
	err := s.Administer(ctx, u, func(tx pgx.Tx, u User) error {
		person, err := touch(ctx, tx, u, id)
		if err == missingPerson {
			return missingLink
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM oidc_links WHERE user_id = $1", id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return missingLink
		}
		if person.Role == Owner {
			if err := s.openID.ownerLeft(ctx, tx); err != nil {
				return err
			}
		}
		return endSignIns(ctx, tx, id)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

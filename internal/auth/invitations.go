package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/audit"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/notices"
)

const (
	// addressLife is how long someone has to open the email that confirms their
	// address, and addressPause the time between two of these to one address.
	addressLife  = time.Hour
	addressPause = 5 * time.Minute
	// mostAddresses is how many addresses can wait for one link at the same time.
	mostAddresses = 100
)

// InvitationRoutes adds what people need to accept an invitation. Secrets are only
// in bodies, because addresses end up in logs.
func (s *Service) InvitationRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /whisperwell/1/invitation/{invitationId}/link", s.Require(signedInOnly(s.copyInvitation)))
	mux.HandleFunc("POST /whisperwell/1/join", httpapi.Handle(s.join))
	mux.HandleFunc("POST /whisperwell/1/join/look", httpapi.Handle(s.lookAtInvitation))
	mux.HandleFunc("POST /whisperwell/1/join/address", httpapi.Handle(s.confirmAddress))
	mux.HandleFunc("POST /whisperwell/1/join/provider", httpapi.Handle(s.joinThroughProvider))
}

// Invitation is one that is about to be made. Without an address it is a link for
// several people.
type Invitation struct {
	Email, Name string
	Role        Role
	Groups      []int64
	Channels    []int64
	// Defaults says whether the default channels come too.
	Defaults bool
	Ends     *time.Time
	Notify   bool
	// Welcome is a message for whoever joins, or nothing.
	Welcome string
}

// Invite saves an invitation and returns its secret. The caller has checked that
// u may make it.
func Invite(ctx context.Context, tx pgx.Tx, u User, i Invitation) (token string, err error) {
	token = newSecret()
	_, err = tx.Exec(ctx, `INSERT INTO invitations (several, email, name, role, groups, invited_by, expires_at, notify, token_hash, token, channels, default_channels, welcome)
		VALUES ($1 = '', lower(nullif($1, '')), $2, $3, coalesce($4::bigint[], '{}'), $5, $6, $7, $8, CASE WHEN $1 = '' THEN $9 END, coalesce($10::bigint[], '{}'), $11, $12)`,
		i.Email, i.Name, i.Role, i.Groups, u.ID, i.Ends, i.Notify, hashSecret(token), token, i.Channels, i.Defaults, i.Welcome)
	return token, err
}

// renewInvitation gives an open invitation to an address another secret, so the
// link from before stops working. The column says why, for the history.
func renewInvitation(ctx context.Context, tx pgx.Tx, id int64, column string) (token string, err error) {
	token = newSecret()
	_, err = tx.Exec(ctx, "UPDATE invitations SET token_hash = $2, "+column+" = clock_timestamp() WHERE invitation_id = $1", id, hashSecret(token))
	return token, err
}

// SendInvitationAgain makes a new secret for the email.
func SendInvitationAgain(ctx context.Context, tx pgx.Tx, id int64) (token string, err error) {
	return renewInvitation(ctx, tx, id, "sent_again_at")
}

// InvitationMessage is the email with an invitation from u. The reader's language
// isn't known, so it's that of u.
func InvitationMessage(ctx context.Context, tx pgx.Tx, u User, to, site, token string) (mail.Message, error) {
	m := mail.Message{To: to,
		Text:   mail.Phrase{Key: "email.invitation", Values: map[string]string{"actor": u.DisplayName}},
		Button: mail.Phrase{Key: "join.title"},
		Link:   JoinLink(site, token),
		Note:   mail.Phrase{Key: "email.invitationNote"},
	}
	err := tx.QueryRow(ctx, "SELECT coalesce(language, '') FROM users WHERE user_id = $1", u.ID).Scan(&m.Language)
	return m, err
}

// JoinLink is the address of the page for a secret. Browsers don't send what is
// after the #.
func JoinLink(site, token string) string { return site + "/join#" + token }

// TellAll sends messages one after the other, without waiting for them.
func (s *Service) TellAll(messages []mail.Message) {
	if s.Mail == nil || len(messages) == 0 {
		return
	}
	go func() {
		for _, m := range messages {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			if err := s.Mail.Send(ctx, m); err != nil {
				slog.Error("send an email", "message", m.Text.Key, "error", err)
			}
			cancel()
		}
	}()
}

// LinksForSeveral says why there can't be links for several people now, or nothing.
func (s *Service) LinksForSeveral(ctx context.Context, tx pgx.Tx) (problem string, err error) {
	if len(s.openID.providers) > 0 {
		return "", nil // a provider says which addresses are whose
	}
	if s.Mail == nil {
		return errNoEmail.Error(), nil // nobody could show that an address is theirs
	}
	if err = passwordsAllowed(ctx, tx); err == errNoPasswords {
		return "Passwords are turned off, so a link for several people doesn't work.", nil
	}
	return "", err
}

// copyInvitation answers with a link to hand over in another way. Whoever has it
// could accept the invitation themselves, so they must be allowed to
// make the same one.
func (s *Service) copyInvitation(w http.ResponseWriter, r *http.Request, u User) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx, id := r.Context(), httpapi.ID(r, "invitationId")
	var token string
	err := s.Administer(ctx, u, func(tx pgx.Tx, u User) error {
		var several, may bool
		var saved string
		err := tx.QueryRow(ctx, `SELECT several, coalesce(token, ''), may_invite_as($2, role) AND may_give_all($3, i)
			FROM invitations i WHERE invitation_id = $1 AND status = 'open' AND (expires_at IS NULL OR expires_at > clock_timestamp())
				AND (role <> 100 OR $2 = 100)`, id, u.Role, u.ID).Scan(&several, &saved, &may)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Fail(http.StatusNotFound, "The invitation was not found.")
		}
		if err != nil {
			return err
		}
		if !may {
			return httpapi.Fail(http.StatusConflict, "You couldn't make an invitation like this one, so you can't have its link.")
		}
		if several {
			token = saved
			_, err = tx.Exec(ctx, "UPDATE invitations SET copied_at = clock_timestamp() WHERE invitation_id = $1", id)
			return err
		}
		token, err = renewInvitation(ctx, tx, id, "copied_at")
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, api.PasswordLink{Token: token})
	return nil
}

var (
	errInvitation = httpapi.Invalid(map[string]string{"token": "This invitation doesn't work any more."})
	errHasAccount = httpapi.Invalid(map[string]string{"email": "This address already has an account."})
)

// invited is someone with a secret that works.
type invited struct {
	id      int64
	several bool
	// email is empty until someone who has a link for several confirmed theirs.
	email, name string
	role        Role
	groups      []int64
	channels    []int64
	defaults    bool
	inviter     string
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

const selectInvited = `SELECT i.invitation_id, i.several, coalesce(i.email::text, a.email, ''), i.name, i.role, i.groups, i.channels, i.default_channels, u.display_name
	FROM invitations i JOIN users u ON u.user_id = i.invited_by
	LEFT JOIN invitation_addresses a ON a.invitation_id = i.invitation_id AND a.hash = $1 AND a.created_at > clock_timestamp() - $2::interval
	WHERE invitation_works(i) AND `

func scanInvited(row pgx.Row) (i invited, err error) {
	err = row.Scan(&i.id, &i.several, &i.email, &i.name, &i.role, &i.groups, &i.channels, &i.defaults, &i.inviter)
	return i, err
}

// findInvited finds what a secret belongs to: an invitation to an address, a link
// for several people, or an address that was typed there.
func findInvited(ctx context.Context, db querier, hash []byte) (invited, error) {
	i, err := scanInvited(db.QueryRow(ctx, selectInvited+"(i.token_hash = $1 OR a.hash IS NOT NULL)", hash, addressLife))
	if errors.Is(err, pgx.ErrNoRows) {
		return i, errInvitation
	}
	return i, err
}

// accept uses up an invitation and makes the account. The caller holds
// lockAdministration and has just found the invitation in the same transaction.
func accept(ctx context.Context, tx pgx.Tx, i invited, name, password string) (int64, error) {
	// First, because an account ends the other invitations to its address.
	var inviter int64
	var notify bool
	var welcome string
	if err := tx.QueryRow(ctx, `UPDATE invitations SET status = CASE WHEN several THEN status ELSE 'used' END, used_at = clock_timestamp()
		WHERE invitation_id = $1 RETURNING invited_by, notify, welcome`, i.id).Scan(&inviter, &notify, &welcome); err != nil {
		return 0, err
	}
	id, err := addAccount(ctx, tx, i.email, name, password, i.role)
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, "INSERT INTO group_members (group_id, user_id) SELECT DISTINCT unnest($1::bigint[]), $2::bigint", i.groups, id)
	if err != nil {
		return id, err
	}
	_, err = tx.Exec(ctx, `SELECT join_channels(ARRAY[$1::bigint], ARRAY(SELECT channel_id FROM channels
		WHERE NOT archived AND (channel_id = ANY($2) OR $3 AND is_default)), NULL)`, id, i.channels, i.defaults)
	if err == nil && notify {
		err = notices.Joined(ctx, tx, inviter, notices.Person{ID: id, Name: name})
	}
	if err == nil && welcome != "" {
		err = notices.Welcome(ctx, tx, id, notices.Person{ID: inviter, Name: i.inviter}, welcome)
	}
	return id, err
}

// refuseInvitation counts secrets that don't work, as for links to a password.
func (s *Service) refuseInvitation(w http.ResponseWriter, r *http.Request, err error) error {
	if err == errInvitation {
		return s.wrongSecret(w, r, err)
	}
	return err
}

// lookAtInvitation says what the page needs. With a link for several people, someone
// needs a provider, or both a password and email. Without them, the answer says what is off.
func (s *Service) lookAtInvitation(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	body, err := httpapi.Read[api.PasswordLink](w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	i, err := findInvited(ctx, s.DB, hashSecret(body.Token))
	if err != nil {
		return s.refuseInvitation(w, r, err)
	}
	err = passwordsAllowed(ctx, s.DB)
	if err == nil && i.several && s.Mail == nil {
		err = errNoEmail
	}
	if err != nil && (err != errNoPasswords && err != errNoEmail || i.several && len(s.openID.providers) == 0) {
		return err
	}
	httpapi.JSON(w, http.StatusOK, api.JoinInvitation{Email: i.email, Name: i.name, Inviter: i.inviter, Passwords: err == nil, Several: i.several})
	return nil
}

// join makes the account of someone who chose a password, and signs them in.
func (s *Service) join(w http.ResponseWriter, r *http.Request) error {
	body, err := httpapi.Read[api.Join](w, r)
	if err != nil {
		return err
	}
	name, problem := CheckName(body.Name)
	if problem != "" {
		return httpapi.Invalid(map[string]string{"name": problem})
	}
	if !GoodPassword(body.Password) {
		return httpapi.Invalid(map[string]string{"password": "Use 12 to 128 characters."})
	}
	ctx, hash := r.Context(), hashSecret(body.Token)
	// Making a password's hash is slow on purpose, so a wrong secret ends here.
	if _, err := findInvited(ctx, s.DB, hash); err != nil {
		return s.refuseInvitation(w, r, err)
	}
	var id int64
	err = s.startSession(w, r, providerLogin{}, func(tx pgx.Tx) (int64, time.Duration, error) {
		if err := audit.Record(ctx, tx, 0, "api"); err != nil {
			return 0, 0, err
		}
		if err := lockAdministration(ctx, tx); err != nil {
			return 0, 0, err
		}
		if err := passwordsAllowed(ctx, tx); err != nil {
			return 0, 0, err
		}
		i, err := findInvited(ctx, tx, hash)
		if err != nil {
			return 0, 0, err
		}
		if i.email == "" {
			return 0, 0, errInvitation // the address isn't confirmed
		}
		if i.several && s.Mail == nil {
			return 0, 0, errNoEmail
		}
		id, err = accept(ctx, tx, i, name, body.Password)
		return id, sessionLife, err
	})
	if err == ErrEmailTaken {
		return errHasAccount
	}
	if err != nil {
		return s.refuseInvitation(w, r, err)
	}
	if err := s.remember(w, r, id); err != nil {
		slog.Error("remember browser", "error", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// confirmAddress sends an email to someone who opened a link for several people.
// The answer is the same whether the address has an account or not.
func (s *Service) confirmAddress(w http.ResponseWriter, r *http.Request) error {
	body, err := httpapi.Read[api.JoinAddress](w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	if s.Mail == nil {
		return errNoEmail
	}
	if err := passwordsAllowed(ctx, s.DB); err != nil {
		return err
	}
	email := strings.TrimSpace(body.Email)
	if a, err := netmail.ParseAddress(email); err != nil || a.Address != email || len(email) > 254 {
		return httpapi.Invalid(map[string]string{"email": "Enter a valid email address."})
	}
	i, err := findInvited(ctx, s.DB, hashSecret(body.Token))
	if err == nil && (!i.several || i.email != "") {
		err = errInvitation
	}
	if err != nil {
		return s.refuseInvitation(w, r, err)
	}
	select {
	case s.waiting <- struct{}{}:
	default:
		slog.Warn("too many people asked for an email at the same time, so a request was refused")
		return errTooMany
	}
	network := s.network(r)
	counters := []counter{count(maxForgottenHere, "join here", strings.ToLower(email), network)}
	if network != "" {
		counters = append([]counter{count(maxForgottenNetwork, "join network", network)}, counters...)
	}
	if err := s.take(w, r, counters, 0, network); err != nil {
		<-s.waiting
		return err
	}
	language := ""
	if body.Language != nil && mail.Known(*body.Language) {
		language = *body.Language
	}
	site := s.Origin(r)
	s.later(func(ctx context.Context) {
		if err := s.sendConfirmation(ctx, i.id, email, language, site); err != nil {
			slog.Error("send a link to confirm an address", "error", err)
		}
	})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) sendConfirmation(ctx context.Context, invitation int64, email, language, site string) error {
	token := newSecret()
	var m *mail.Message
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		m = nil
		// One at a time for each address and each invitation, so that two requests
		// can't both be the first, or the last.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(712407, hashtext(lower($1)))", email); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT FROM invitations WHERE invitation_id = $1 FOR UPDATE", invitation); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM invitation_addresses WHERE hash IN (SELECT hash FROM invitation_addresses
			WHERE created_at <= clock_timestamp() - $1::interval FOR UPDATE SKIP LOCKED)`, addressLife); err != nil {
			return err
		}
		added, err := tx.Exec(ctx, `INSERT INTO invitation_addresses (hash, invitation_id, email) SELECT $1, $2, lower($3)
			WHERE NOT EXISTS (SELECT FROM invitation_addresses WHERE email = lower($3) AND created_at > clock_timestamp() - $4::interval)
				AND (SELECT count(*) FROM invitation_addresses WHERE invitation_id = $2) < $5`,
			hashSecret(token), invitation, email, addressPause, mostAddresses)
		if err != nil || added.RowsAffected() == 0 {
			return err
		}
		m = &mail.Message{To: email, Language: language,
			Text:   mail.Phrase{Key: "email.confirm"},
			Button: mail.Phrase{Key: "join.title"},
			Link:   JoinLink(site, token),
			Note:   mail.Phrase{Key: "email.confirmNote"},
		}
		var chosen *string
		err = tx.QueryRow(ctx, "SELECT language FROM users WHERE email_matches(email, $1)", email).Scan(&chosen)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		// They have an account. Only the owner of the address gets to know that.
		if chosen != nil {
			m.Language = *chosen
		}
		m.Text, m.Note = mail.Phrase{Key: "email.hasAccount"}, mail.Phrase{Key: "email.hasAccountNote"}
		m.Button, m.Link = mail.Phrase{Key: "signIn.submit"}, site+"/sign-in"
		return err
	})
	if err != nil || m == nil {
		return err
	}
	if err := s.Mail.Send(ctx, *m); err != nil {
		// Nothing arrived, so the next request doesn't have to wait.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, undone := s.DB.Exec(ctx, "DELETE FROM invitation_addresses WHERE hash = $1", hashSecret(token))
		return errors.Join(err, undone)
	}
	return nil
}

// joinThroughProvider answers with the provider's address. The attempt remembers
// the invitation, which shows that the person has its link. With one for several
// people, the provider also shows which address is theirs.
func (s *Service) joinThroughProvider(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	body, err := httpapi.Read[api.JoinProvider](w, r)
	if err != nil {
		return err
	}
	p := s.openID.provider(body.Provider)
	if p == nil {
		return httpapi.Fail(http.StatusNotFound, "The sign-in provider was not found.")
	}
	ctx, hash := r.Context(), hashSecret(body.Token)
	if _, err := findInvited(ctx, s.DB, hash); err != nil {
		return s.refuseInvitation(w, r, err)
	}
	about, err := p.discover(oidc.ClientContext(ctx, providerHTTP))
	if err != nil {
		return httpapi.Fail(http.StatusServiceUnavailable, "The sign-in provider can't be reached.")
	}
	a := p.newAttempt(about, "/")
	if _, err := s.DB.Exec(ctx, "INSERT INTO oidc_attempts (cookie_hash, expires_at, invitation_hash) VALUES ($1, $2, $3)",
		p.attemptHash(a.cookie), time.Now().Add(attemptLife), hash); err != nil {
		return err
	}
	p.attemptCookie(w, a.cookie, int(attemptLife.Seconds()))
	httpapi.JSON(w, http.StatusOK, api.JoinAt{Url: a.url})
	return nil
}

var (
	errUseLink      = errors.New("use-link")
	errOtherAddress = errors.New("other-address")
)

// invitedAccount makes the account of someone whose verified address was invited.
// hash is the secret of the invitation whose page they came from, or nil. It finds
// no rows if there is no invitation. The caller holds lockAdministration, and has
// checked that the provider may speak for the address.
func invitedAccount(ctx context.Context, tx pgx.Tx, person *identity, hash []byte) (int64, error) {
	if hash != nil {
		i, err := findInvited(ctx, tx, hash)
		if err == nil {
			if i.email == "" { // a link for several people
				i.email = person.email
				return accept(ctx, tx, i, accountName(person, i.name), "")
			}
			var same bool
			if err := tx.QueryRow(ctx, "SELECT email_matches($1::text, $2)", i.email, person.email).Scan(&same); err != nil {
				return 0, err
			}
			if !same {
				return 0, errOtherAddress
			}
			return accept(ctx, tx, i, accountName(person, i.name), "")
		}
		if err == errInvitation {
			// It ended while they were away. They get no other invitation that they
			// never saw, and no ordinary account instead of what it promised.
			err = errUseLink
		}
		return 0, err
	}
	// The one with the most rights counts. Those of administrators need the link,
	// and an ordinary account would take the address away from it.
	i, err := scanInvited(tx.QueryRow(ctx, selectInvited+"email_matches(i.email, $3) ORDER BY i.role, i.invitation_id DESC LIMIT 1", []byte{}, addressLife, person.email))
	if err != nil {
		return 0, err
	}
	if i.role == Owner || i.role == Administrator {
		return 0, errUseLink
	}
	return accept(ctx, tx, i, accountName(person, i.name), "")
}

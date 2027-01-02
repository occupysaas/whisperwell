// Package auth knows who is making a request: people signed in through the web
// app, and API clients with an email address and an API token.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	netmail "net/mail"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/audit"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/mail"
)

const (
	cookieName  = "whisperwell_session"
	sessionLife = 30 * 24 * time.Hour
	tokenPrefix = "whisperwell_"

	// MinPassword and MaxPassword are for the number of characters.
	MinPassword = 12
	MaxPassword = 128
)

// User is a person with an account.
type User struct {
	ID          int64
	Email       string
	DisplayName string
	// Role is Member if AddUser gets none.
	Role     Role
	Active   bool
	TimeZone string
	Created  time.Time
	// The rest is about bots, whose type isn't 0, and what the server allows someone.
	BotType, BotOwner               int64
	CanCreateUsers, CanChangeEmails bool
	// session or key is the hash of what the request came with.
	session, key []byte
}

// API returns u in the API's format. The email address and the time zone are
// only for u and for administrators.
func (u User) API(viewer User) api.User {
	out := api.User{UserId: u.ID, DisplayName: u.DisplayName, Active: u.Active}
	if u.ID == viewer.ID || viewer.Administrator() {
		out.EmailAddress, out.TimeZone = &u.Email, &u.TimeZone
	}
	return out
}

// Service signs people in and checks requests.
type Service struct {
	DB *pgxpool.Pool
	// Origin is the site's address as the client sees it, without a final slash.
	Origin func(*http.Request) string
	// Mail is nil if email isn't set up.
	Mail *mail.Sender
	// Proxies are the networks of proxies that say where a request comes from.
	Proxies []netip.Prefix
	// Committed is called after a change that programs may have to hear of.
	Committed func()
	// openID is set by OIDCRoutes.
	openID *openID
	// waiting and sending have a place for each email about a forgotten password.
	waiting, sending chan struct{}
}

// Kinds of bots, with Zulip's numbers. One for incoming webhooks can only send messages. One
// for outgoing webhooks can use the API too, and its messages go to another server.
const (
	GeneralBot  = 1
	WebhookBot  = 2
	OutgoingBot = 3
)

var errWebhook = httpapi.Fail(http.StatusForbidden, "A bot for incoming webhooks can only send messages.")

var errSignIn = httpapi.Fail(http.StatusUnauthorized, "Sign in, or send an email address and API token that work.")

// Require passes the signed-in user to h, and answers 401 if there is none.
func (s *Service) Require(h func(http.ResponseWriter, *http.Request, User) error) http.HandlerFunc {
	return httpapi.Handle(func(w http.ResponseWriter, r *http.Request) error {
		user, ok, err := s.user(r)
		if err != nil {
			return err
		}
		if !ok {
			if r.Header.Get("Authorization") != "" {
				return s.wrongSecret(w, r, errSignIn)
			}
			return errSignIn
		}
		return h(w, r, user)
	})
}

// user finds who sent r. A request with an Authorization header never falls
// back to the session, so a client with a bad token finds out.
func (s *Service) user(r *http.Request) (User, bool, error) {
	u, ok, err := s.anyUser(r)
	if ok && u.BotType == WebhookBot {
		return User{}, false, errWebhook
	}
	return u, ok, err
}

func (s *Service) anyUser(r *http.Request) (User, bool, error) {
	if r.Header.Get("Authorization") != "" {
		scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if strings.EqualFold(scheme, "Bearer") {
			if strings.HasPrefix(value, tokenPrefix) {
				return s.userByToken(r.Context(), "", value)
			}
		}
		email, token, ok := r.BasicAuth()
		if !ok || email == "" {
			return User{}, false, nil
		}
		return s.userByToken(r.Context(), email, token)
	}
	return s.SessionUser(r)
}

// personHeader says for whom the web app sends a request. All tabs of a browser
// have the same cookie, so one that is still open from someone else would act for
// whoever signed in last.
const personHeader = "Whisperwell-Person"

// SessionUser finds who sent r by the session cookie alone.
func (s *Service) SessionUser(r *http.Request) (User, bool, error) {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return User{}, false, nil
	}
	hash := hashSecret(cookie.Value)
	user, ok, err := s.one(r.Context(), `SELECT `+Columns+` FROM users u JOIN sessions s USING (user_id)
		WHERE s.token_hash = $1 AND s.expires_at > clock_timestamp() AND u.active`, hash)
	user.session = hash
	if meant := r.Header.Get(personHeader); ok && meant != "" && meant != strconv.FormatInt(user.ID, 10) {
		return User{}, false, nil
	}
	return user, ok, err
}

// stillIn fails if the session or key that u came with has ended since. Call it
// after taking a lock that whoever ends them waits for: a request can begin
// before someone becomes an owner, and finish after.
func stillIn(ctx context.Context, tx pgx.Tx, u User) error {
	var in bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM sessions WHERE token_hash = $2 AND user_id = $1 AND expires_at > clock_timestamp())
		OR EXISTS (SELECT FROM api_tokens t WHERE token_hash = $3 AND user_id = $1 AND (NOT program OR key_end(t) > clock_timestamp()))`, u.ID, u.session, u.key).Scan(&in)
	if err == nil && !in {
		return errSignIn
	}
	return err
}

// Now is what is true of a request's session or key at this moment.
type Now struct {
	OK    bool // it's good, and the account is active
	Role  Role
	Until *time.Time // when it ends by itself
}

// Still asks whether the session or key that u came with is good now, together with
// the other questions of a batch.
func Still(batch *pgx.Batch, u User) *Now {
	now := &Now{}
	batch.Queue(`SELECT u.role, coalesce(s.expires_at, key_end(t)) FROM users u
		LEFT JOIN sessions s ON s.token_hash = $2 AND s.user_id = u.user_id AND s.expires_at > clock_timestamp()
		LEFT JOIN api_tokens t ON t.token_hash = $3 AND t.user_id = u.user_id AND (NOT t.program OR key_end(t) > clock_timestamp())
		WHERE u.user_id = $1 AND u.active AND (s.token_hash IS NOT NULL OR t.token_hash IS NOT NULL)`, u.ID, u.session, u.key).QueryRow(func(row pgx.Row) error {
		err := row.Scan(&now.Role, &now.Until)
		now.OK = err == nil
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	return now
}

// ErrKeyForm means that a request has something that can't be an API key.
var ErrKeyForm = errors.New("the API key is malformed")

// KeyUser finds who sent r by the email address and API key in it alone. Many
// wrong keys from one network give an error with status 429.
func (s *Service) KeyUser(w http.ResponseWriter, r *http.Request) (User, bool, error) {
	email, key, ok := r.BasicAuth()
	email, key = strings.TrimSpace(email), strings.TrimSpace(key)
	if ok && email != "" {
		if user, ok, err := s.userByToken(r.Context(), email, key); ok || err != nil {
			return user, ok, err
		}
	}
	var refusal error
	if secret, ok := strings.CutPrefix(key, tokenPrefix); (!ok || len(secret) != len(newSecret())) && !programForm(key) {
		refusal = ErrKeyForm
	}
	return User{}, false, s.wrongSecret(w, r, refusal)
}

// AddressUser finds the webhook bot whose key is in an address. Addresses end up in the
// settings and logs of other tools, so no other key works there.
func (s *Service) AddressUser(w http.ResponseWriter, r *http.Request, key string) (User, bool, error) {
	user, ok, err := s.userByToken(r.Context(), "", strings.TrimSpace(key))
	if err != nil || ok && user.BotType == WebhookBot {
		return user, ok, err
	}
	return User{}, false, s.wrongSecret(w, r, nil)
}

// BearerUser finds who sent r by the key alone, as programs for Slack send it.
func (s *Service) BearerUser(w http.ResponseWriter, r *http.Request, key string) (User, bool, error) {
	user, ok, err := s.userByToken(r.Context(), "", strings.TrimSpace(key))
	if err != nil || ok {
		return user, ok, err
	}
	return User{}, false, s.wrongSecret(w, r, nil)
}

func (s *Service) userByToken(ctx context.Context, email, token string) (User, bool, error) {
	hash := hashSecret(token)
	var user User
	var noted bool
	err := s.DB.QueryRow(ctx, `SELECT `+Columns+`, coalesce(t.last_used_at > now() - interval '1 minute', false) FROM users u JOIN api_tokens t USING (user_id)
		WHERE t.token_hash = $1 AND (NOT t.program OR key_end(t) > clock_timestamp()) AND ($2 = '' OR email_matches(u.email, $2)) AND u.active`, hash, email).Scan(append(user.Fields(), &noted)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, err
	}
	user.key = hash
	if noted { // once a minute is exact enough
		return user, true, nil
	}
	// Thousands may do this at the same time, so it doesn't wait for the disk. All of a
	// batch is one transaction.
	batch := &pgx.Batch{}
	batch.Queue("SELECT set_config('synchronous_commit', 'off', true)")
	batch.Queue(`UPDATE api_tokens t SET last_used_at = clock_timestamp()
		WHERE token_hash = $1 AND (last_used_at IS NULL OR last_used_at <= clock_timestamp() - interval '1 minute')
		AND (NOT program OR key_end(t) > clock_timestamp())`, hash)
	now := Still(batch, user)
	err = s.DB.SendBatch(ctx, batch).Close()
	return user, now.OK, err
}

// Bot is a bot as if it had just sent a request with the key that it has now. Without a key,
// it can't change anything.
func (s *Service) Bot(ctx context.Context, id int64) (User, bool, error) {
	var user User
	err := s.DB.QueryRow(ctx, `SELECT `+Columns+`, (SELECT token_hash FROM api_tokens t WHERE t.user_id = u.user_id AND NOT t.program LIMIT 1)
		FROM users u WHERE u.user_id = $1 AND u.bot_type IS NOT NULL AND u.active`, id).Scan(append(user.Fields(), &user.key)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	return user, err == nil, err
}

// Columns are the columns of users, as u, that ScanUser reads.
const Columns = `u.user_id, u.email::text, u.display_name, u.role, u.active, u.time_zone,
	u.created_at, coalesce(u.bot_type, 0), coalesce(u.bot_owner_id, 0), u.can_create_users, u.can_change_emails`

// Fields are where a row of Columns goes.
func (u *User) Fields() []any {
	return []any{&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.Active, &u.TimeZone, &u.Created, &u.BotType, &u.BotOwner, &u.CanCreateUsers, &u.CanChangeEmails}
}

// ScanUser reads a row of Columns.
func ScanUser(row pgx.CollectableRow) (User, error) {
	var u User
	return u, row.Scan(u.Fields()...)
}

func (s *Service) one(ctx context.Context, sql string, args ...any) (User, bool, error) {
	rows, err := s.DB.Query(ctx, sql, args...)
	if err != nil {
		return User{}, false, err
	}
	user, err := pgx.CollectExactlyOneRow(rows, ScanUser)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	return user, err == nil, err
}

// ErrEmailTaken means that an account already has the email address.
var ErrEmailTaken = errors.New("another account uses this email address")

// AddUser creates an account and returns its ID.
func AddUser(ctx context.Context, db *pgxpool.Pool, u User, password string) (int64, error) {
	if a, err := netmail.ParseAddress(u.Email); err != nil || a.Address != u.Email {
		return 0, errors.New("the email address is not valid")
	}
	name, problem := CheckName(u.DisplayName)
	if problem != "" {
		return 0, errors.New(problem)
	}
	if !GoodPassword(password) {
		return 0, errors.New("the password must have at least 12 and at most 128 characters")
	}
	if u.Role == 0 {
		u.Role = Member
	}
	var id int64
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := audit.Record(ctx, tx, 0, "cli"); err != nil {
			return err
		}
		if err := lockAdministration(ctx, tx); err != nil { // it joins channels
			return err
		}
		var err error
		id, err = CreateUser(ctx, tx, u.Email, name, password, u.Role)
		return err
	})
	return id, err
}

// GoodPassword says whether a new password is allowed.
func GoodPassword(password string) bool {
	n := utf8.RuneCountInString(password)
	return n >= MinPassword && n <= MaxPassword
}

// CreateUser adds an account whose details have been checked, puts it in the default
// channels, and returns its ID. The password can be empty: then there is none.
func CreateUser(ctx context.Context, tx pgx.Tx, email, name, password string, role Role) (id int64, err error) {
	if id, err = addAccount(ctx, tx, email, name, password, role); err == nil {
		err = startAccount(ctx, tx, id)
	}
	return id, err
}

// addAccount only saves the account. An invitation says itself which channels it
// starts in.
func addAccount(ctx context.Context, tx pgx.Tx, email, name, password string, role Role) (id int64, err error) {
	hash := ""
	if password != "" {
		hash = hashPassword(password)
	}
	err = tx.QueryRow(ctx, `INSERT INTO users (email, display_name, password_hash, role)
		VALUES ($1, $2, $3, $4) RETURNING user_id`, email, name, hash, role).Scan(&id)
	return id, EmailTaken(err)
}

// startAccount puts a new account where everyone starts. Whatever makes accounts
// calls it, except for invitations.
func startAccount(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, "SELECT join_default_channels(ARRAY[$1::bigint])", id)
	return err
}

// EmailTaken returns ErrEmailTaken if that is why saving an account failed, and
// err otherwise.
func EmailTaken(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "users_email" {
		return ErrEmailTaken
	}
	return err
}

// Secrets have 130 random bits or more, so a fast hash is enough for them.
func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func newSecret() string { return rand.Text() + rand.Text() }

// Adapted from Zulip: zerver/models/users.py, zerver/lib/users.py,
// zerver/views/users.py and zerver/actions/users.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. An owner who can sign in always
// remains, and becoming an owner ends every way in that the account had.

package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/audit"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

// Role says what someone may do in the organization. The numbers are Zulip's.
type Role int

const (
	Owner         Role = 100
	Administrator Role = 200
	Moderator     Role = 300
	Member        Role = 400
	Guest         Role = 600
)

// Valid says whether there is such a role.
func (r Role) Valid() bool {
	return r == Owner || r == Administrator || r == Moderator || r == Member || r == Guest
}

// Administrator is true for owners too.
func (u User) Administrator() bool { return u.Role == Owner || u.Role == Administrator }

var (
	adminOnly = httpapi.Fail(http.StatusForbidden, "Only server administrators can manage accounts.")
	// ErrOwnerOnly means that only an owner may do that.
	ErrOwnerOnly       = httpapi.Fail(http.StatusForbidden, "Only an owner can do this.")
	errBotRole         = httpapi.Fail(http.StatusBadRequest, "A bot can't have a higher role than its owner.")
	errMorePermissions = httpapi.Fail(http.StatusConflict, "The server gave this account a permission that yours doesn't have.")
	// ErrLastOwner means that a change would leave no owner who can sign in.
	ErrLastOwner = httpapi.Fail(http.StatusConflict, "Keep at least one active owner who can sign in.")
)

// Change runs one change to accounts or groups at a time. do gets u as they are
// after waiting, and decides whether they may make the change.
func (s *Service) Change(ctx context.Context, u User, do func(tx pgx.Tx, u User) error) error {
	return s.Begin(ctx, func(tx pgx.Tx) error {
		if err := audit.Record(ctx, tx, u.ID, "api"); err != nil {
			return err
		}
		if err := lockAdministration(ctx, tx); err != nil {
			return err
		}
		if err := stillIn(ctx, tx, u); err != nil {
			return err
		}
		// Without a lock on the row, which others take after the one on the sign-in
		// settings. Roles only change under the lock on the administration.
		rows, err := tx.Query(ctx, "SELECT "+Columns+" FROM users u WHERE u.user_id = $1", u.ID)
		if err != nil {
			return err
		}
		now, err := pgx.CollectExactlyOneRow(rows, ScanUser)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !now.Active {
			return errSignIn
		}
		if err != nil {
			return err
		}
		return do(tx, now)
	})
}

// Administer is Change for administrators.
func (s *Service) Administer(ctx context.Context, u User, do func(tx pgx.Tx, u User) error) error {
	if !u.Administrator() {
		return adminOnly
	}
	return s.Change(ctx, u, func(tx pgx.Tx, u User) error {
		if !u.Administrator() {
			return adminOnly
		}
		return do(tx, u)
	})
}

// FindUser reads an account and locks it. Without one the error is pgx.ErrNoRows. The
// server's own bot isn't found, because nobody changes it.
func FindUser(ctx context.Context, tx pgx.Tx, id int64) (User, error) {
	rows, err := tx.Query(ctx, "SELECT "+Columns+" FROM users u WHERE u.user_id = $1 AND u.server_bot IS NULL FOR NO KEY UPDATE", id)
	if err != nil {
		return User{}, err
	}
	return pgx.CollectExactlyOneRow(rows, ScanUser)
}

// MayEnter says whether u may get a way into the account of person: a password
// link, or its email address. Whoever is in has the rights of that account, so it
// can't have more than u. Not even an owner gets a permission from the server
// that way. They can deactivate the account, which ends the permission.
func (u User) MayEnter(person User) bool {
	return u.ID == person.ID || (u.Role == Owner || person.Role != Owner) &&
		(u.CanCreateUsers || !person.CanCreateUsers) && (u.CanChangeEmails || !person.CanChangeEmails)
}

// touch finds an account that u is about to change. Only owners may change owners,
// because whoever controls an owner's account controls everything.
func touch(ctx context.Context, tx pgx.Tx, u User, id int64) (User, error) {
	person, err := FindUser(ctx, tx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return person, missingPerson
	}
	if err == nil && person.Role == Owner && u.Role != Owner {
		return person, ErrOwnerOnly
	}
	return person, err
}

// signsIn is true for a person u who has a way in that works. The settings are s,
// and $1 has the issuers of the providers that are set up.
const signsIn = `u.active AND u.bot_type IS NULL AND (s.passwords AND u.password_hash <> ''
	OR EXISTS (SELECT FROM oidc_links l WHERE l.user_id = u.user_id AND l.issuer = ANY($1)))`

// ownerLeft fails if no owner can sign in. Call it after the change. The caller
// holds lockAdministration.
func (o *openID) ownerLeft(ctx context.Context, tx pgx.Tx) error {
	var left bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users u CROSS JOIN sign_in_settings s WHERE u.role = 100 AND "+signsIn+")", o.issuers()).Scan(&left)
	if err == nil && !left {
		return ErrLastOwner
	}
	return err
}

// SetRole gives a person another role. It replaces one that a provider's group
// put aside. The caller has checked that it's allowed.
func (s *Service) SetRole(ctx context.Context, tx pgx.Tx, person User, role Role) error {
	if person.Role == role {
		return nil
	}
	if person.BotOwner != 0 {
		var most Role
		if err := tx.QueryRow(ctx, "SELECT role FROM users WHERE user_id = $1", person.BotOwner).Scan(&most); err != nil {
			return err
		}
		if role < most { // lower numbers are higher roles
			return errBotRole
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE users SET role = $2, kept_role = NULL WHERE user_id = $1", person.ID, role); err != nil {
		return err
	}
	if role == Owner {
		// An administrator could have got in before, and must not be an owner that way.
		if _, err := tx.Exec(ctx, "UPDATE users SET password_hash = '' WHERE user_id = $1", person.ID); err != nil {
			return err
		}
		return endAccess(ctx, tx, person.ID)
	}
	if person.Role == Owner {
		return s.openID.ownerLeft(ctx, tx)
	}
	return nil
}

// Deactivate turns off a person's account and those of their bots, and ends every
// way into them and the invitations that they made. The caller has checked that it's allowed.
func (s *Service) Deactivate(ctx context.Context, tx pgx.Tx, person User) error {
	rows, err := tx.Query(ctx, `UPDATE users SET active = false, can_create_users = false, can_change_emails = false
		WHERE active AND (user_id = $1 OR bot_owner_id = $1) RETURNING user_id`, person.ID)
	if err != nil {
		return err
	}
	ended, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ended {
		if err := endAccess(ctx, tx, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE invitations SET status = 'revoked' WHERE status = 'open' AND invited_by = ANY($1)", ended); err != nil {
		return err
	}
	if person.Role == Owner {
		return s.openID.ownerLeft(ctx, tx)
	}
	return nil
}

// ChangeEmail gives an account another address, and signs its person out. Links
// to providers stay, because they belong to the person and not to the address.
func ChangeEmail(ctx context.Context, tx pgx.Tx, id int64, email string) error {
	if _, err := tx.Exec(ctx, "UPDATE users SET email = $2, reset_hash = NULL, reset_until = NULL WHERE user_id = $1", id, email); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM password_requests WHERE user_id = $1", id); err != nil {
		return err
	}
	return endSessions(ctx, tx, id, nil)
}

// FirstOwner makes the oldest administrator who can sign in the owner, if there
// is no owner yet. That is so in a database from before there were roles.
func (s *Service) FirstOwner(ctx context.Context) error {
	return s.Begin(ctx, func(tx pgx.Tx) error {
		if err := audit.Record(ctx, tx, 0, "upgrade"); err != nil {
			return err
		}
		if err := lockAdministration(ctx, tx); err != nil {
			return err
		}
		var people, owners bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE server_bot IS NULL), EXISTS (SELECT FROM users WHERE role = 100)").Scan(&people, &owners); err != nil || owners || !people {
			return err
		}
		var id int64
		err := tx.QueryRow(ctx, `SELECT u.user_id FROM users u CROSS JOIN sign_in_settings s
			WHERE u.role = 200 AND `+signsIn+" ORDER BY u.user_id LIMIT 1 FOR NO KEY UPDATE OF u", s.openID.issuers()).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("There is no owner, and no administrator who can sign in could become one. Run whisperwell allow-passwords and whisperwell add-user -admin")
			return nil
		}
		if err != nil {
			return err
		}
		// Someone else may still have a link to set the password, a session or a key.
		// The password itself stays, or nobody could get in.
		if _, err := tx.Exec(ctx, "UPDATE users SET role = 100, kept_role = NULL WHERE user_id = $1", id); err != nil {
			return err
		}
		if err := endAccess(ctx, tx, id); err != nil {
			return err
		}
		slog.Info("The oldest administrator who can sign in is now the owner", "user", id)
		return nil
	})
}

// Permission is something that only someone at the server can allow a person. It
// works only while they are an administrator.
type Permission string

const (
	CreateUsers  Permission = "create-users"
	ChangeEmails Permission = "change-emails"
)

// Has says whether u has the permission and may use it.
func (u User) Has(p Permission) bool {
	return u.Administrator() && (p == CreateUsers && u.CanCreateUsers || p == ChangeEmails && u.CanChangeEmails)
}

// Allow gives a permission to the administrator with this address, or takes it back.
func Allow(ctx context.Context, db *pgxpool.Pool, p Permission, email string, allow bool) error {
	column, ok := map[Permission]string{CreateUsers: "can_create_users", ChangeEmails: "can_change_emails"}[p]
	if !ok {
		return errors.New("the permission is create-users or change-emails")
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := audit.Record(ctx, tx, 0, "cli"); err != nil {
			return err
		}
		if err := lockAdministration(ctx, tx); err != nil {
			return err
		}
		var id int64
		var had bool
		err := tx.QueryRow(ctx, "SELECT user_id, "+column+" FROM users WHERE email_matches(email, $1) AND ($2 = false OR active AND administrator) FOR NO KEY UPDATE", email, allow).Scan(&id, &had)
		if errors.Is(err, pgx.ErrNoRows) {
			if allow {
				return errors.New("no active administrator has this address")
			}
			return errors.New("nobody has this address")
		}
		if err != nil || had == allow {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE users SET "+column+" = $2 WHERE user_id = $1", id, allow); err != nil || !allow {
			return err
		}
		// Another administrator may have a link, a session or a key from before.
		return endAccess(ctx, tx, id)
	})
}

// Zulip allows no more in a name, because it's written into messages.
const (
	maxName    = 100
	notInAName = "*`\\>\"@"
)

var likeAMention = regexp.MustCompile(`\|\d+$`)

// CheckName returns the name without the space around it, or what is wrong with it
// in Zulip's words.
func CheckName(name string) (clean, problem string) {
	name = strings.TrimSpace(name)
	switch {
	case utf8.RuneCountInString(name) > maxName:
		return "", "Name too long!"
	case name == "":
		return "", "Name must not be empty!"
	case strings.ContainsAny(name, notInAName) || strings.ContainsFunc(name, unprintable):
		return "", "Invalid characters in name!"
	case likeAMention.MatchString(name):
		// Name|15 means the person with number 15.
		return "", "Invalid format!"
	}
	return name, ""
}

func unprintable(r rune) bool {
	return unicode.IsControl(r) || r == utf8.RuneError || r&0xfffe == 0xfffe || r >= 0xfdd0 && r <= 0xfdef
}

// cleanName makes a name from a provider one that is allowed. It may be empty.
func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unprintable(r) || strings.ContainsRune(notInAName, r) {
			return ' '
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if runes := []rune(name); len(runes) > maxName {
		name = strings.TrimSpace(string(runes[:maxName]))
	}
	return strings.TrimSpace(likeAMention.ReplaceAllString(name, ""))
}

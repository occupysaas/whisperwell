// Adapted from Zulip: zerver/views/users.py, zerver/lib/users.py and
// zerver/lib/email_validation.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with Whisperwell's rules for owners.

package people

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	netmail "net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const maxComment = 2000

func unauthorized(message string) *zulipapi.Error {
	return &zulipapi.Error{Code: "UNAUTHORIZED_PRINCIPAL", Message: message}
}

var (
	errNobody      = zulipapi.Fail("No such user")
	errDeactivated = zulipapi.Fail("User is deactivated")
	errNotAllowed  = zulipapi.Fail("Insufficient permission")
	errAdminOnly   = unauthorized("Must be an organization administrator")
	errOwnerOnly   = unauthorized("Must be an organization owner")
)

// Users adds Zulip's operations for people.
func (s *Service) Users(a *zulipapi.API) {
	a.Handle("get-presence", s.realmPresence)
	a.Handle("update-presence", s.updatePresence)
	a.Handle("get-user-presence", s.userPresence)
	a.Handle("get-user-status", s.getStatus)
	a.Handle("update-status", func(c *zulipapi.Call) (any, error) { return s.setStatus(c, false) })
	a.Handle("update-status-for-user", func(c *zulipapi.Call) (any, error) { return s.setStatus(c, true) })
	a.Handle("mute-user", s.mute)
	a.Handle("unmute-user", s.mute)
	a.Handle("get-alert-words", s.changeAlerts)
	a.Handle("add-alert-words", s.changeAlerts)
	a.Handle("remove-alert-words", s.changeAlerts)
	a.Handle("update-settings", func(c *zulipapi.Call) (any, error) { return s.changeSettings(c, false) })
	a.Handle("update-realm-user-settings-defaults", func(c *zulipapi.Call) (any, error) { return s.changeSettings(c, true) })
	a.Handle("get-users", s.getUsers)
	a.Handle("get-own-user", s.getOwnUser)
	a.Handle("get-user", func(c *zulipapi.Call) (any, error) { return s.getUser(c, byID(c)) })
	a.Handle("get-user-by-email", func(c *zulipapi.Call) (any, error) { return s.getUser(c, s.byEmail(c)) })
	a.Handle("create-user", s.createUser)
	a.Handle("update-user", func(c *zulipapi.Call) (any, error) { return s.updateUser(c, byID(c)) })
	a.Handle("update-user-by-email", func(c *zulipapi.Call) (any, error) { return s.updateUser(c, s.byEmail(c)) })
	a.Handle("deactivate-user", s.deactivateUser)
	a.Handle("deactivate-own-user", s.deactivateOwnUser)
	a.Handle("reactivate-user", s.reactivateUser)
	s.fieldRoutes(a)
}

// condition chooses people with SQL about users as u. Its arguments start at $1.
type condition struct {
	sql  string
	args []any
}

func byID(c *zulipapi.Call) condition { return condition{"u.user_id = $1", []any{c.ID("user_id")}} }

// sees is SQL that is true if the caller sees the address of u. It asks for the
// caller's role again, because they may just have lost it.
func sees(c *zulipapi.Call) string {
	return seenBy(c.User.ID)
}

func seenBy(person int64) string {
	return fmt.Sprintf("sees_address((SELECT v.role FROM users v WHERE v.user_id = %d AND v.active), u.email_visibility)", person)
}

var placeholder = regexp.MustCompile(`^user(\d+)@(.+)$`)

// byEmail finds the person with an address that the caller may see, or with the
// one that stands in for an address.
func (s *Service) byEmail(c *zulipapi.Call) condition {
	return s.withEmail(c, strings.TrimSpace(c.Path("email")))
}

func (s *Service) withEmail(c *zulipapi.Call, email string) condition {
	if found := placeholder.FindStringSubmatch(strings.ToLower(email)); found != nil && found[2] == strings.ToLower(s.domain(c)) {
		if id, err := strconv.ParseInt(found[1], 10, 64); err == nil {
			// If it is also someone else's real address, it finds neither of them.
			return condition{"(u.user_id = $2 OR email_matches(u.email, $1) AND " + sees(c) + `)
				AND (SELECT count(*) FROM users r WHERE r.user_id = $2 OR email_matches(r.email, $1)) = 1`, []any{email, id}}
		}
	}
	return condition{"email_matches(u.email, $1) AND " + sees(c), []any{email}}
}

// domain is what follows the @ in an address that stands in for a hidden one.
func (s *Service) domain(c *zulipapi.Call) string {
	const none = "whisperwell.invalid"
	site, err := url.Parse(s.Auth.Origin(c.Request))
	if err != nil || site.Hostname() == "" {
		return none
	}
	if _, err := netip.ParseAddr(site.Hostname()); err == nil {
		return none
	}
	return site.Hostname()
}

// profile is a person in Zulip's format.
type profile struct {
	UserID        int64     `json:"user_id"`
	Email         string    `json:"email"`
	DeliveryEmail *string   `json:"delivery_email"`
	FullName      string    `json:"full_name"`
	Role          auth.Role `json:"role"`
	IsOwner       bool      `json:"is_owner"`
	IsAdmin       bool      `json:"is_admin"`
	IsGuest       bool      `json:"is_guest"`
	IsActive      *bool     `json:"is_active,omitempty"`
	IsBot         bool      `json:"is_bot"`
	DateJoined    string    `json:"date_joined"`
	Timezone      string    `json:"timezone"`
	AvatarURL     string    `json:"avatar_url"`
	AvatarVersion int       `json:"avatar_version"`
	avatarMedium  string
	avatarSource  string // U for one that they chose, and J for ours
	// Imports aren't built yet.
	IsImportedStub bool `json:"is_imported_stub"`

	SystemBot    bool            `json:"is_system_bot,omitempty"`
	BotType      *int64          `json:"bot_type,omitempty"`
	BotOwnerID   json.RawMessage `json:"bot_owner_id,omitempty"`
	ProfileData  *map[int64]said `json:"profile_data,omitempty"`
	MaxMessageID *int64          `json:"max_message_id,omitempty"`
}

// read returns the people that the condition chooses, as the caller sees them.
func (s *Service) read(c *zulipapi.Call, who condition, fields bool) ([]profile, error) {
	who.sql = "u.server_bot IS NULL AND (" + who.sql + ")"
	return profiles(c.Request.Context(), s.DB, c.User.ID, s.domain(c), who, fields)
}

// profiles is read for a reader, with the domain of the site as they know it. It has
// the server's own bot too, unless who leaves it out.
func profiles(ctx context.Context, db querier, reader int64, domain string, who condition, fields bool) ([]profile, error) {
	rows, err := db.Query(ctx, "SELECT "+auth.Columns+", u.server_bot IS NOT NULL, u.email_visibility = 1, "+PictureSQL+", u.picture_version, "+seenBy(reader)+" FROM users u WHERE "+who.sql+" ORDER BY u.user_id", who.args...)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (profile, error) {
		var u auth.User
		var system, everyone, visible bool
		var picture *string
		var version int
		if err := row.Scan(append(u.Fields(), &system, &everyone, &picture, &version, &visible)...); err != nil {
			return profile{}, err
		}
		p := profile{
			UserID: u.ID, Email: Address(domain, u.ID, u.Email, everyone || system), FullName: u.DisplayName, Role: u.Role,
			IsOwner: u.Role == auth.Owner, IsAdmin: u.Administrator(), IsGuest: u.Role == auth.Guest,
			IsActive: &u.Active, SystemBot: system, IsBot: u.BotType != 0, DateJoined: u.Created.UTC().Format("2006-01-02T15:04+00:00"), Timezone: u.TimeZone,
			AvatarURL: Picture(u.ID, picture, false), AvatarVersion: version, avatarMedium: Picture(u.ID, picture, true), avatarSource: "J",
		}
		if picture != nil {
			p.avatarSource = "U"
		}
		if u.ID == reader || visible || system {
			p.DeliveryEmail = &u.Email
		}
		if p.IsBot {
			p.BotType, p.BotOwnerID = &u.BotType, json.RawMessage("null")
			if u.BotOwner != 0 {
				p.BotOwnerID = json.RawMessage(strconv.FormatInt(u.BotOwner, 10))
			}
		} else if fields {
			p.ProfileData = &map[int64]said{}
		}
		return p, nil
	})
	if err != nil || !fields {
		return found, err
	}
	ids := make([]int64, len(found))
	for i, p := range found {
		ids[i] = p.UserID
	}
	all, err := answers(ctx, db, reader, ids)
	for i, p := range found {
		if own := all[p.UserID]; own != nil && p.ProfileData != nil {
			found[i].ProfileData = &own
		}
	}
	return found, err
}

func (s *Service) getUsers(c *zulipapi.Call) (any, error) {
	var in struct {
		Fields bool     `json:"include_custom_profile_fields"`
		IDs    *[]int64 `json:"user_ids"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	who := condition{sql: "true"}
	if in.IDs != nil {
		who = condition{"u.user_id = ANY($1)", []any{*in.IDs}}
	}
	all, err := s.read(c, who, in.Fields)
	return map[string]any{"members": all}, err
}

func (s *Service) getUser(c *zulipapi.Call, who condition) (any, error) {
	var in struct {
		Fields bool `json:"include_custom_profile_fields"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	found, err := s.read(c, who, in.Fields)
	if err == nil && len(found) == 0 {
		err = errNobody
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"user": found[0]}, nil
}

func (s *Service) getOwnUser(c *zulipapi.Call) (any, error) {
	found, err := s.read(c, condition{"u.user_id = $1", []any{c.User.ID}}, true)
	if err == nil && len(found) == 0 {
		err = errNobody
	}
	if err != nil {
		return nil, err
	}
	err = s.DB.QueryRow(c.Request.Context(), "SELECT coalesce(newest_received($1), -1)", c.User.ID).Scan(&found[0].MaxMessageID)
	return found[0], err
}

// find locks the person that u wants to change, and checks that u may change
// people like that at all.
func find(ctx context.Context, tx pgx.Tx, u auth.User, who condition, deactivatedToo, botsToo bool) (auth.User, error) {
	rows, err := tx.Query(ctx, "SELECT "+auth.Columns+" FROM users u WHERE u.server_bot IS NULL AND ("+who.sql+") FOR NO KEY UPDATE OF u", who.args...)
	if err != nil {
		return auth.User{}, err
	}
	person, err := pgx.CollectExactlyOneRow(rows, auth.ScanUser)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && person.BotType != 0 && !botsToo:
		return person, errNobody
	case err != nil:
		return person, err
	case !person.Active && !deactivatedToo:
		return person, errDeactivated
	case !u.Administrator() && (person.BotType == 0 || person.BotOwner != u.ID):
		return person, errNotAllowed
	}
	return person, nil
}

func validEmail(email string) bool {
	a, err := netmail.ParseAddress(email)
	return err == nil && a.Address == email && len(email) <= 254
}

func (s *Service) createUser(c *zulipapi.Call) (any, error) {
	if !c.User.Administrator() {
		return nil, errAdminOnly
	}
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		FullName string `json:"full_name"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	var id int64
	err := s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if !u.Administrator() {
			return errAdminOnly
		}
		if !u.Has(auth.CreateUsers) {
			return zulipapi.Fail("User not authorized to create users")
		}
		name, problem := auth.CheckName(in.FullName)
		if problem != "" {
			return zulipapi.Fail(problem)
		}
		if !validEmail(in.Email) {
			return zulipapi.Fail("Bad name or username")
		}
		var taken bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE email_matches(email, $1))", in.Email).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return zulipapi.Fail("Email is already in use.")
		}
		if !auth.GoodPassword(in.Password) {
			return zulipapi.Fail("The password is too weak.")
		}
		var err error
		if id, err = auth.CreateUser(ctx, tx, in.Email, name, in.Password, auth.Member); err == auth.ErrEmailTaken {
			return zulipapi.Fail("Email is already in use.")
		}
		return err
	})
	return map[string]any{"user_id": id}, err
}

func (s *Service) updateUser(c *zulipapi.Call, who condition) (any, error) {
	var in struct {
		FullName *string    `json:"full_name"`
		Role     *auth.Role `json:"role"`
		NewEmail *string    `json:"new_email"`
		Fields   []answer   `json:"profile_data"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Role != nil && !in.Role.Valid() {
		return nil, zulipapi.Fail("Invalid role: Value error, Not in the list of possible values")
	}
	ctx := c.Request.Context()
	var moved *mail.Message
	err := s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		moved = nil
		person, err := find(ctx, tx, u, who, true, true)
		if err != nil {
			return err
		}
		if u.Role == auth.Guest && person.ID != u.ID {
			return errGuest // a bot from before they became one, which they can only turn off
		}
		if in.NewEmail != nil && !u.Has(auth.ChangeEmails) {
			return zulipapi.Fail("User not authorized to change user emails")
		}
		if in.Role != nil && *in.Role != person.Role {
			// Whoever owns a bot may change it, but never its role.
			if (*in.Role == auth.Owner || person.Role == auth.Owner) && u.Role != auth.Owner {
				return errOwnerOnly
			}
			if !u.Administrator() {
				return errAdminOnly
			}
			if err := s.Auth.SetRole(ctx, tx, person, *in.Role); err == auth.ErrLastOwner {
				return zulipapi.Fail("The owner permission cannot be removed from the only organization owner.")
			} else if err != nil {
				return err
			}
		}
		if in.FullName != nil && *in.FullName != person.DisplayName && strings.TrimSpace(*in.FullName) != "" {
			name, problem := auth.CheckName(*in.FullName)
			if problem != "" {
				return zulipapi.Fail(problem)
			}
			if _, err := tx.Exec(ctx, "UPDATE users SET display_name = $2 WHERE user_id = $1", person.ID, name); err != nil {
				return err
			}
		}
		if err := setProfile(ctx, tx, u, person, in.Fields); err != nil {
			return err
		}
		if in.NewEmail != nil && !strings.EqualFold(*in.NewEmail, person.Email) {
			moved, err = s.changeEmail(ctx, tx, u, person, *in.NewEmail)
			return err
		}
		return nil
	})
	if err == nil && moved != nil {
		s.Auth.Tell(*moved)
	}
	return nil, err
}

// changeEmail returns the message to the old address, if email is set up.
func (s *Service) changeEmail(ctx context.Context, tx pgx.Tx, u, person auth.User, email string) (*mail.Message, error) {
	// Whoever has the address of an account can get into it.
	if person.Role == auth.Owner && u.Role != auth.Owner {
		return nil, errOwnerOnly
	}
	if !u.MayEnter(person) {
		return nil, errNotAllowed
	}
	if !validEmail(email) {
		return nil, zulipapi.Fail("Invalid new email address.")
	}
	var active bool
	err := tx.QueryRow(ctx, "SELECT active FROM users WHERE email_matches(email, $1)", email).Scan(&active)
	if err == nil && active {
		return nil, zulipapi.Fail("New email value error: Already has an account.")
	}
	if err == nil {
		return nil, zulipapi.Fail("New email value error: Account has been deactivated.")
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err := auth.ChangeEmail(ctx, tx, person.ID, email); err != nil {
		return nil, err
	}
	if !person.Active || person.BotType != 0 {
		return nil, nil
	}
	return s.message(ctx, tx, person, mail.Phrase{Key: "email.addressChanged"}, mail.Phrase{Key: "email.addressChangedNote"})
}

func (s *Service) message(ctx context.Context, tx pgx.Tx, person auth.User, text, note mail.Phrase) (*mail.Message, error) {
	m := &mail.Message{To: person.Email, Text: text, Note: note}
	err := tx.QueryRow(ctx, "SELECT coalesce(language, '') FROM users WHERE user_id = $1", person.ID).Scan(&m.Language)
	return m, err
}

func (s *Service) deactivateUser(c *zulipapi.Call) (any, error) {
	var in struct {
		Actions map[string]json.RawMessage `json:"actions"`
		Comment *string                    `json:"deactivation_notification_comment"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if in.Comment != nil && utf8.RuneCountInString(*in.Comment) > maxComment {
		return nil, zulipapi.Fail(fmt.Sprintf("deactivation_notification_comment is too long (limit: %d characters)", maxComment))
	}
	ctx := c.Request.Context()
	var goodbye *mail.Message
	err := s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		goodbye = nil
		person, err := find(ctx, tx, u, byID(c), false, false)
		if err != nil {
			return err
		}
		if person.Role == auth.Owner && u.Role != auth.Owner {
			return errOwnerOnly
		}
		for _, value := range in.Actions {
			if string(value) != "false" && string(value) != "null" {
				// M6 does it. Leaving it out silently would look as if it was done.
				return zulipapi.Fail("Whisperwell can't delete someone's messages or profile yet. Deactivate them without that.")
			}
		}
		if err := s.Auth.Deactivate(ctx, tx, person); err == auth.ErrLastOwner {
			return zulipapi.Fail("Cannot deactivate the only organization owner")
		} else if err != nil {
			return err
		}
		if in.Comment == nil {
			return nil
		}
		if s.Auth.Mail == nil {
			return zulipapi.Fail("Email isn't set up.")
		}
		goodbye, err = s.message(ctx, tx, person, mail.Phrase{Key: "email.deactivated"}, mail.Phrase{})
		if err == nil {
			goodbye.Title = *in.Comment
		}
		return err
	})
	if err == nil && goodbye != nil {
		s.Auth.Tell(*goodbye)
	}
	return nil, err
}

func (s *Service) deactivateOwnUser(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		last := func(owner bool, entity string) error {
			return &zulipapi.Error{Code: "CANNOT_DEACTIVATE_LAST_USER", Message: "Cannot deactivate the only " + entity + ".",
				Data: map[string]any{"is_last_owner": owner, "entity": entity}}
		}
		var others bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE active AND server_bot IS NULL AND user_id <> $1)", u.ID).Scan(&others); err != nil {
			return err
		}
		if !others {
			return last(false, "user")
		}
		if err := s.Auth.Deactivate(ctx, tx, u); err == auth.ErrLastOwner {
			return last(true, "organization owner")
		} else if err != nil {
			return err
		}
		return nil
	})
}

// reactivateUser brings an account back with its role and groups. Its person has
// to sign in again.
func (s *Service) reactivateUser(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		person, err := find(ctx, tx, u, byID(c), true, true)
		if err != nil {
			return err
		}
		if person.Role == auth.Owner && u.Role != auth.Owner && !person.Active {
			return errOwnerOnly
		}
		if person.BotType != 0 && !person.Active {
			if err := botReturns(ctx, tx, u, person); err != nil {
				return err
			}
		}
		// A bot whose owner is gone belongs to whoever brings it back.
		_, err = tx.Exec(ctx, `UPDATE users SET active = true, bot_owner_id = CASE
				WHEN bot_type IS NULL OR EXISTS (SELECT FROM users o WHERE o.user_id = users.bot_owner_id AND o.active) THEN bot_owner_id
				ELSE $2 END
			WHERE user_id = $1 AND NOT active`, person.ID, u.ID)
		return err
	})
}

// Adapted from Zulip: zerver/views/invite.py, zerver/actions/invites.py and
// zerver/lib/email_validation.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. Secrets are stored as hashes, only
// owners see invitations for owners, a link for several people never makes
// administrators, and each person has a limit for emails.

package people

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	netmail "net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const (
	invitationLife = 10 * 24 * time.Hour
	// maxInvitationLife is 10 years, in minutes.
	maxInvitationLife = 10 * 366 * 24 * 60
	maxInvited        = 100 // at once
	maxWelcome        = 8000
	// Emails in 24 hours, sending again included.
	maxEmailsMember        = 100
	maxEmailsAdministrator = 1000
	// invitationPause is the time between two emails to one address.
	invitationPause = 5 * time.Minute
)

var (
	errNoInvitation   = zulipapi.Fail("No such invitation")
	errInvitationUsed = zulipapi.Fail("Invitation already used or deactivated.")
	// Without the code that this message has elsewhere, as in Zulip.
	errInviteAdmin       = zulipapi.Fail("Must be an organization administrator")
	errInvitationRevoked = zulipapi.Fail("Invitation has already been revoked")
)

// Invitations adds Zulip's operations for invitations.
func (s *Service) Invitations(a *zulipapi.API) {
	for id, h := range map[string]zulipapi.Handler{
		"get-invites":         s.getInvitations,
		"send-invites":        s.sendInvitations,
		"create-invite-link":  s.makeInvitationLink,
		"revoke-email-invite": s.revokeInvitation(false),
		"revoke-invite-link":  s.revokeInvitation(true),
		"resend-email-invite": s.sendInvitationAgain,
	} {
		a.Handle(id, noGuests(noBots(h)))
	}
}

func noBots(h zulipapi.Handler) zulipapi.Handler {
	return func(c *zulipapi.Call) (any, error) {
		if c.User.BotType != 0 {
			return nil, zulipapi.Fail("This endpoint does not accept bot requests.")
		}
		return h(c)
	}
}

// refusal is why nobody or not everybody was invited. Each problem is an address,
// what is wrong, and whether it has a deactivated account.
func refusal(message string, problems [][]any, sent, limit bool) error {
	if problems == nil {
		problems = [][]any{}
	}
	return &zulipapi.Error{Code: "INVITATION_FAILED", Message: message, Data: map[string]any{
		"errors": problems, "sent_invitations": sent, "daily_limit_reached": limit, "license_limit_reached": false,
	}}
}

// wanted is what someone asks for, of one address or of a link.
type wanted struct {
	Emails   string          `json:"invitee_emails"`
	Expires  json.RawMessage `json:"invite_expires_in_minutes"`
	Role     *auth.Role      `json:"invite_as"`
	Channels []int64         `json:"stream_ids"`
	Groups   []int64         `json:"group_ids"`
	Defaults bool            `json:"include_realm_default_subscriptions"`
	Notify   *bool           `json:"notify_referrer_on_join"`
	Welcome  *string         `json:"welcome_message_custom_text"`

	ends *time.Time
}

// welcome is what whoever joins gets to read, or nothing.
func (in *wanted) welcome() string {
	if in.Welcome == nil {
		return ""
	}
	return strings.TrimSpace(*in.Welcome)
}

func readWanted(c *zulipapi.Call) (wanted, error) {
	var in wanted
	if err := c.Read(&in); err != nil {
		return in, err
	}
	// Many backticks need a long line around the quotation, which must fit too.
	if text := in.welcome(); utf8.RuneCountInString(text) > maxWelcome || utf8.RuneCountInString(markup.Quote(text)) > maxWelcome+1000 {
		return in, zulipapi.Fail(fmt.Sprintf("welcome_message_custom_text is too long (limit: %d characters)", maxWelcome))
	}
	if strings.ContainsRune(in.welcome(), 0) {
		return in, zulipapi.Fail("Message must not contain null bytes")
	}
	if in.Role == nil {
		role := auth.Member
		in.Role = &role
	}
	life := invitationLife
	switch text := string(in.Expires); text {
	case "":
	case "null":
		return in, nil // it never ends
	default:
		var minutes int64
		if json.Unmarshal(in.Expires, &minutes) != nil || minutes < 1 || minutes > maxInvitationLife {
			return in, zulipapi.Fail("Invalid invite_expires_in_minutes")
		}
		life = time.Duration(minutes) * time.Minute
	}
	ends := time.Now().Add(life)
	in.ends = &ends
	return in, nil
}

// checkRole says whether u may invite people as role.
func checkRole(u auth.User, role auth.Role) error {
	switch {
	case role == auth.Owner && u.Role != auth.Owner:
		return errOwnerOnly
	case role < auth.Member && !u.Administrator():
		return errInviteAdmin
	}
	return nil
}

// check says whether u may give people the channels and groups that in names.
func (in *wanted) check(ctx context.Context, tx pgx.Tx, u auth.User) error {
	in.Channels = distinct(in.Channels)
	for _, id := range in.Channels {
		var open bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM channels_for($1) f JOIN channels c USING (channel_id)
			WHERE f.channel_id = $2 AND f.can_open AND NOT c.archived)`, u.ID, id).Scan(&open); err != nil {
			return err
		}
		if !open {
			return zulipapi.Fail(fmt.Sprintf("Invalid channel ID %d. No invites were sent.", id))
		}
	}
	var may bool
	if err := tx.QueryRow(ctx, "SELECT may_invite_to_channels($1, $2)", u.ID, in.Channels).Scan(&may); err != nil {
		return err
	}
	if !may {
		return zulipapi.Fail("You do not have permission to subscribe other users to channels.")
	}
	in.Groups = distinct(in.Groups)
	for _, id := range in.Groups {
		g, err := changeable(ctx, tx, u, id, false, canAdd)
		if err != nil {
			return err
		}
		if g.managed {
			return errProviderManages
		}
	}
	if in.Welcome != nil && !u.Administrator() {
		return errInviteAdmin
	}
	return nil
}

// readAddresses takes addresses apart: one on each line, or with commas between
// them, and names if there are any. What isn't an address stays as it is.
func readAddresses(text string) []netmail.Address {
	all := []netmail.Address{}
	seen := map[string]bool{}
	add := func(a netmail.Address) {
		if key := strings.ToLower(a.Address); key != "" && !seen[key] {
			seen[key] = true
			all = append(all, a)
		}
	}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if list, err := netmail.ParseAddressList(line); err == nil {
			for _, a := range list {
				add(*a)
			}
			continue
		}
		for part := range strings.SplitSeq(line, ",") {
			part = strings.TrimSpace(part)
			if a, err := netmail.ParseAddress(part); err == nil {
				add(*a)
			} else {
				add(netmail.Address{Address: part})
			}
		}
	}
	return all
}

func (s *Service) sendInvitations(c *zulipapi.Call) (any, error) {
	in, err := readWanted(c)
	if err != nil {
		return nil, err
	}
	ctx, site := c.Request.Context(), s.Auth.Origin(c.Request)
	var messages []mail.Message
	var skipped [][]any
	err = s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		messages, skipped = nil, nil
		if ok, err := access.May(ctx, tx, u.ID, access.Invite); err != nil || !ok {
			return cmpError(err, errNotAllowed)
		}
		if err := checkRole(u, *in.Role); err != nil {
			return err
		}
		if in.Emails == "" {
			return zulipapi.Fail("You must specify at least one email address.")
		}
		if err := in.check(ctx, tx, u); err != nil {
			return err
		}
		people := readAddresses(in.Emails)
		if len(people) > maxInvited {
			return refusal(fmt.Sprintf("Invite at most %d people at once.", maxInvited), nil, false, false)
		}
		people, skipped, err = invitable(ctx, tx, people)
		if err != nil {
			return err
		}
		if s.Auth.Mail != nil {
			addresses := []string{}
			for _, p := range people {
				addresses = append(addresses, p.Address)
			}
			if err := countEmails(ctx, tx, u, addresses); err != nil {
				return err
			}
		}
		for _, p := range people {
			token, err := auth.Invite(ctx, tx, u, auth.Invitation{Email: p.Address, Name: p.Name, Role: *in.Role, Groups: in.Groups, Channels: in.Channels, Defaults: in.Defaults, Ends: in.ends, Notify: in.Notify == nil || *in.Notify, Welcome: in.welcome()})
			if err != nil {
				return err
			}
			m, err := auth.InvitationMessage(ctx, tx, u, p.Address, site, token)
			if err != nil {
				return err
			}
			messages = append(messages, m)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Auth.TellAll(messages)
	if len(skipped) > 0 {
		return nil, refusal("Some of those addresses are already using Whisperwell, so we didn't send them an invitation. We did send invitations to everyone else!", skipped, true, false)
	}
	return nil, nil
}

// invitable returns those without an account, and the others with the reason.
func invitable(ctx context.Context, tx pgx.Tx, people []netmail.Address) (good []netmail.Address, skipped [][]any, err error) {
	var wrong [][]any
	for _, p := range people {
		if !validEmail(p.Address) {
			wrong = append(wrong, []any{p.Address, "Invalid address.", false})
			continue
		}
		var active bool
		err := tx.QueryRow(ctx, "SELECT active FROM users WHERE email_matches(email, $1)", p.Address).Scan(&active)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if _, problem := auth.CheckName(p.Name); problem != "" {
				p.Name = "" // the person chooses one
			}
			good = append(good, p)
		case err != nil:
			return nil, nil, err
		case active:
			skipped = append(skipped, []any{p.Address, "Already has an account.", false})
		default:
			skipped = append(skipped, []any{p.Address, "Account has been deactivated.", true})
		}
	}
	if len(wrong) > 0 {
		return nil, nil, refusal("Some emails did not validate, so we didn't send any invitations.", append(wrong, skipped...), false, false)
	}
	if len(good) == 0 {
		return nil, nil, refusal("We weren't able to invite anyone.", skipped, false, false)
	}
	return good, skipped, nil
}

// countEmails counts emails that u is about to send, or refuses all of them. The
// caller holds the lock of auth.Service.Change, so two requests can't pass together.
func countEmails(ctx context.Context, tx pgx.Tx, u auth.User, addresses []string) error {
	if _, err := tx.Exec(ctx, "DELETE FROM invitation_emails WHERE sent_at <= clock_timestamp() - interval '24 hours'"); err != nil {
		return err
	}
	var sent int
	var recent []string
	if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM invitation_emails WHERE user_id = $1),
		ARRAY(SELECT a FROM unnest($2::text[]) AS a WHERE EXISTS (SELECT FROM invitation_emails e
			WHERE e.email = lower(a) AND e.sent_at > clock_timestamp() - $3::interval))`, u.ID, addresses, invitationPause).Scan(&sent, &recent); err != nil {
		return err
	}
	most := maxEmailsMember
	if u.Administrator() {
		most = maxEmailsAdministrator
	}
	if sent+len(addresses) > most {
		return refusal("To protect users, Whisperwell limits the number of invitations you can send in one day. Because you have reached the limit, no invitations were sent.", nil, false, true)
	}
	if len(recent) > 0 {
		problems := [][]any{}
		for _, address := range recent {
			problems = append(problems, []any{address, "Was invited less than 5 minutes ago.", false})
		}
		return refusal("Some of those addresses got an invitation less than 5 minutes ago, so we didn't send any. Try again later.", problems, false, false)
	}
	_, err := tx.Exec(ctx, "INSERT INTO invitation_emails (user_id, email) SELECT $1, lower(a) FROM unnest($2::text[]) AS a", u.ID, addresses)
	return err
}

func (s *Service) makeInvitationLink(c *zulipapi.Call) (any, error) {
	in, err := readWanted(c)
	if err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	var token string
	err = s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if ok, err := access.May(ctx, tx, u.ID, access.InviteSeveral); err != nil || !ok {
			return cmpError(err, errNotAllowed)
		}
		if err := checkRole(u, *in.Role); err != nil {
			return err
		}
		if *in.Role < auth.Moderator {
			return zulipapi.Fail("Anyone who gets hold of a link for several people can use it, so it can't make owners or administrators. Invite them by email.")
		}
		if problem, err := s.Auth.LinksForSeveral(ctx, tx); err != nil {
			return err
		} else if problem != "" {
			return zulipapi.Fail(problem)
		}
		if err := in.check(ctx, tx, u); err != nil {
			return err
		}
		var err error
		token, err = auth.Invite(ctx, tx, u, auth.Invitation{Role: *in.Role, Groups: in.Groups, Channels: in.Channels, Defaults: in.Defaults, Ends: in.ends, Notify: true, Welcome: in.welcome()})
		return err
	})
	if err != nil {
		return nil, err
	}
	c.Writer.Header().Set("Cache-Control", "no-store")
	return map[string]any{"invite_link": auth.JoinLink(s.Auth.Origin(c.Request), token)}, nil
}

// getInvitations lists what u can change: their own, and all for administrators.
// Those for owners are only for owners. A link for several people is only for
// someone who could make the same one, as when copying it.
func (s *Service) getInvitations(c *zulipapi.Call) (any, error) {
	site := s.Auth.Origin(c.Request)
	rows, err := s.DB.Query(c.Request.Context(), `SELECT invitation_id, several, coalesce(email::text, ''), role, invited_by, created_at, expires_at, notify,
			CASE WHEN may_invite_as($4, role) AND may_give_all($1, i) THEN coalesce(token, '') ELSE '' END
		FROM invitations i WHERE status = 'open' AND (expires_at IS NULL OR expires_at > clock_timestamp())
			AND ($2 OR invited_by = $1) AND (role <> 100 OR $3) ORDER BY several, invitation_id`, c.User.ID, c.User.Administrator(), c.User.Role == auth.Owner, c.User.Role)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
		var id, by int64
		var several, notify bool
		var email, token string
		var role auth.Role
		var made time.Time
		var ends *time.Time
		if err := row.Scan(&id, &several, &email, &role, &by, &made, &ends, &notify, &token); err != nil {
			return nil, err
		}
		out := map[string]any{"id": id, "invited_by_user_id": by, "invited": made.Unix(), "expiry_date": nil, "invited_as": role, "is_multiuse": several}
		if ends != nil {
			out["expiry_date"] = ends.Unix()
		}
		if several && token != "" {
			out["link_url"] = auth.JoinLink(site, token)
		}
		if !several {
			out["email"], out["notify_referrer_on_join"] = email, notify
		}
		return out, nil
	})
	c.Writer.Header().Set("Cache-Control", "no-store")
	return map[string]any{"invites": all}, err
}

// accessInvitation finds an open invitation that u may change, and its address.
func accessInvitation(ctx context.Context, tx pgx.Tx, u auth.User, id int64, several bool) (email string, err error) {
	var by int64
	var role auth.Role
	var status string
	var over bool
	err = tx.QueryRow(ctx, `SELECT invited_by, role, status, coalesce(email::text, ''), coalesce(expires_at <= clock_timestamp(), false)
		FROM invitations WHERE invitation_id = $1 AND several = $2`, id, several).Scan(&by, &role, &status, &email, &over)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNoInvitation
	}
	if err != nil {
		return "", err
	}
	if !several && (status != "open" || over) {
		return "", errInvitationUsed
	}
	if role == auth.Owner && u.Role != auth.Owner {
		return "", errOwnerOnly
	}
	if by != u.ID && !u.Administrator() {
		return "", errInviteAdmin
	}
	if status != "open" {
		return "", errInvitationRevoked
	}
	return email, nil
}

func (s *Service) revokeInvitation(several bool) zulipapi.Handler {
	return func(c *zulipapi.Call) (any, error) {
		ctx, id := c.Request.Context(), c.ID("invite_id")
		return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
			if err := stillInvites(u); err != nil {
				return err
			}
			if _, err := accessInvitation(ctx, tx, u, id, several); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "UPDATE invitations SET status = 'revoked' WHERE invitation_id = $1", id)
			return err
		})
	}
}

// stillInvites checks a role again that may have changed while waiting.
func stillInvites(u auth.User) error {
	if u.Role == auth.Guest {
		return errGuest
	}
	return nil
}

// sendInvitationAgain makes a new link, because nobody can read the one from before.
func (s *Service) sendInvitationAgain(c *zulipapi.Call) (any, error) {
	ctx, id := c.Request.Context(), c.ID("invite_id")
	var m mail.Message
	err := s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if err := stillInvites(u); err != nil {
			return err
		}
		// Revoking doesn't need the permission, but this makes a link that works.
		if ok, err := access.May(ctx, tx, u.ID, access.Invite); err != nil || !ok {
			return cmpError(err, errNotAllowed)
		}
		email, err := accessInvitation(ctx, tx, u, id, false)
		if err != nil {
			return err
		}
		var may bool
		if err := tx.QueryRow(ctx, "SELECT may_invite_as($2, role) AND may_give_all($3, i) FROM invitations i WHERE invitation_id = $1", id, u.Role, u.ID).Scan(&may); err != nil {
			return err
		}
		if !may {
			return errNotAllowed
		}
		if s.Auth.Mail == nil {
			return zulipapi.Fail("Email isn't set up.")
		}
		if err := countEmails(ctx, tx, u, []string{email}); err != nil {
			return err
		}
		token, err := auth.SendInvitationAgain(ctx, tx, id)
		if err != nil {
			return err
		}
		m, err = auth.InvitationMessage(ctx, tx, u, email, s.Auth.Origin(c.Request), token)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.Auth.TellAll([]mail.Message{m})
	return nil, nil
}

package auth

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

const (
	// How long someone keeps what the provider has taken away, at most.
	groupSessionLife = 12 * time.Hour

	maxClaimedGroups     = 1000
	maxProviderGroupName = 255
	maxGroupMappings     = 500
	maxAdminGroups       = 100
)

func validProviderGroup(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.RuneCountInString(name) <= maxProviderGroupName && !strings.ContainsRune(name, 0)
}

// findClaim finds a claim by its name, or one inside another by a path such as
// realm_access.roles. Names can have dots too, so the longest name that is there
// wins at each level. It returns nil if there is none.
func findClaim(claims map[string]any, name string) any {
	for end := len(name); end > 0; end = strings.LastIndexByte(name[:end], '.') {
		claim := claims[name[:end]]
		if claim == nil {
			continue
		}
		if end == len(name) {
			return claim
		}
		inside, _ := claim.(map[string]any)
		return findClaim(inside, name[end+1:])
	}
	return nil
}

// readGroups takes someone's groups from what the provider says about them.
func (i *identity) readGroups(claims map[string]any, name string) {
	claim := findClaim(claims, name)
	i.groups, i.groupsProblem = groupNames(claim), ""
	if claim == nil {
		i.groupsProblem = api.ProviderSettingsGroupsProblemMissing
	} else if i.groups == nil {
		i.groupsProblem = api.ProviderSettingsGroupsProblemUnusable
	}
}

// groupNames reads the claim with someone's groups. It returns nil if the claim
// can't be used, which is not the same as being in no group. Names that no
// mapping can have are left out.
func groupNames(claim any) []string {
	var all []any
	switch claim := claim.(type) {
	case string:
		all = []any{claim}
	case []any:
		all = claim
	default:
		return nil
	}
	if len(all) > maxClaimedGroups {
		return nil
	}
	names := []string{}
	for _, v := range all {
		name, ok := v.(string)
		if !ok {
			return nil
		}
		if validProviderGroup(name) {
			names = append(names, name)
		}
	}
	return names
}

// lockAdministration makes changes to accounts wait for each other. Take it
// before any other lock.
func lockAdministration(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('account administration'))")
	return err
}

// begin runs change in a transaction, and again if PostgreSQL ended it to
// resolve a deadlock. Changing several groups at once can cause one, because a
// change in a project locks the groups of two people one after the other.
func (s *Service) begin(ctx context.Context, change func(pgx.Tx) error) error {
	for try := 1; ; try++ {
		err := pgx.BeginFunc(ctx, s.DB, change)
		var pg *pgconn.PgError
		if try == 3 || !errors.As(err, &pg) || pg.Code != "40P01" {
			return err
		}
	}
}

// followGroups gives the person who is signing in through p the groups and the
// administrator rights that p says, if p is the one that decides about them. It
// returns how long the session may last. The caller holds lockAdministration and
// the person's row.
func (o *openID) followGroups(ctx context.Context, tx pgx.Tx, id int64, p *provider, person *identity) (time.Duration, error) {
	var mapped bool
	var admins []string
	var decides string
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM provider_groups), administrator_groups, groups_provider FROM sign_in_settings").Scan(&mapped, &admins, &decides)
	if err != nil {
		return 0, err
	}
	if !mapped && len(admins) == 0 {
		return sessionLife, nil
	}
	if p.ID != decides {
		return groupSessionLife, nil
	}
	if person.groups == nil {
		slog.Warn("OpenID groups were not updated", "provider", p.ID, "reason", person.groupsProblem, "claim", p.GroupsClaim)
		_, err := tx.Exec(ctx, `INSERT INTO group_problems (provider, problem, at) VALUES ($1, $2, now())
			ON CONFLICT (provider) DO UPDATE SET problem = excluded.problem, at = excluded.at`, p.ID, person.groupsProblem)
		return groupSessionLife, err
	}
	if len(admins) > 0 {
		admin := slices.ContainsFunc(admins, func(name string) bool { return slices.Contains(person.groups, name) })
		if err := o.setAdministrator(ctx, tx, id, admin); err != nil {
			return 0, err
		}
	}

	// Whoever changes one of these groups by hand finishes first.
	rows, err := tx.Query(ctx, `SELECT g.group_id FROM groups g
		WHERE g.group_id IN (SELECT group_id FROM provider_groups)
			AND EXISTS (SELECT FROM group_members m WHERE m.group_id = g.group_id AND m.user_id = $1)
				<> EXISTS (SELECT FROM provider_groups p WHERE p.group_id = g.group_id AND p.provider_group = ANY($2))
		ORDER BY g.group_id FOR UPDATE`, id, person.groups)
	if err != nil {
		return 0, err
	}
	changed, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(changed) == 0 {
		return groupSessionLife, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM group_members WHERE user_id = $1 AND group_id = ANY($2)
		AND group_id NOT IN (SELECT group_id FROM provider_groups WHERE provider_group = ANY($3))`, id, changed, person.groups); err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO group_members (group_id, user_id)
		SELECT DISTINCT group_id, $1::bigint FROM provider_groups WHERE group_id = ANY($2) AND provider_group = ANY($3)
		ON CONFLICT DO NOTHING`, id, changed, person.groups)
	return groupSessionLife, err
}

// setAdministrator never takes the rights from the last active administrator
// who can sign in.
func (o *openID) setAdministrator(ctx context.Context, tx pgx.Tx, id int64, admin bool) error {
	if !admin {
		var is bool
		if err := tx.QueryRow(ctx, "SELECT administrator FROM users WHERE user_id = $1", id).Scan(&is); err != nil || !is {
			return err
		}
		if err := o.administratorLeft(ctx, tx, id); err == errLastAdministrator {
			slog.Warn("The last administrator who can sign in is in no administrator group at the provider, and stays an administrator")
			return nil
		} else if err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, "UPDATE users SET administrator = $2 WHERE user_id = $1 AND administrator <> $2", id, admin)
	return err
}

var errLastAdministrator = errors.New("no other active administrator can sign in")

// administratorLeft fails unless an active administrator other than this
// account can sign in.
func (o *openID) administratorLeft(ctx context.Context, tx pgx.Tx, except int64) error {
	var left bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM users u CROSS JOIN sign_in_settings s
			WHERE u.user_id <> $1 AND u.active AND u.administrator
				AND (s.passwords AND u.password_hash <> ''
					OR EXISTS (SELECT FROM oidc_links l WHERE l.user_id = u.user_id AND l.issuer = ANY($2))))`, except, o.issuers()).Scan(&left)
	if err == nil && !left {
		return errLastAdministrator
	}
	return err
}

// mapGroups saves the parts of the settings about groups that were sent.
// The caller holds lockAdministration.
func (o *openID) mapGroups(ctx context.Context, tx pgx.Tx, in api.SignInChange) error {
	if in.Groups != nil {
		ids := []int64{}
		for _, m := range *in.Groups {
			ids = append(ids, m.GroupId)
		}
		// Wait for changes by hand to these groups. Later ones are refused.
		found, err := tx.Exec(ctx, "SELECT FROM groups WHERE group_id = ANY($1) AND built_in IS NULL ORDER BY group_id FOR UPDATE", ids)
		if err != nil {
			return err
		}
		slices.Sort(ids)
		if int(found.RowsAffected()) != len(slices.Compact(ids)) {
			return httpapi.Invalid(map[string]string{"groups": "Choose groups that exist and aren't built in."})
		}
		if _, err := tx.Exec(ctx, "DELETE FROM provider_groups"); err != nil {
			return err
		}
		for _, m := range *in.Groups {
			if _, err := tx.Exec(ctx, `INSERT INTO provider_groups (provider_group, group_id)
				SELECT $1::text, group_id FROM groups WHERE group_id = $2 ON CONFLICT DO NOTHING`, m.ProviderGroup, m.GroupId); err != nil {
				return err
			}
		}
	}
	if in.AdministratorGroups != nil {
		admins := append([]string{}, *in.AdministratorGroups...)
		slices.Sort(admins)
		if _, err := tx.Exec(ctx, "UPDATE sign_in_settings SET administrator_groups = $1", slices.Compact(admins)); err != nil {
			return err
		}
	}
	if in.GroupsProvider != nil {
		if _, err := tx.Exec(ctx, "UPDATE sign_in_settings SET groups_provider = $1", *in.GroupsProvider); err != nil {
			return err
		}
	}
	// Sessions that began before must not outlast the ones that begin now.
	_, err := tx.Exec(ctx, `UPDATE sessions SET expires_at = least(expires_at, $1) WHERE issuer IS NOT NULL
		AND (EXISTS (SELECT FROM provider_groups) OR EXISTS (SELECT FROM sign_in_settings WHERE administrator_groups <> '{}'))`,
		time.Now().Add(groupSessionLife))
	return err
}

func checkGroups(in api.SignInChange) error {
	if in.Groups != nil {
		if len(*in.Groups) > maxGroupMappings {
			return httpapi.Invalid(map[string]string{"groups": "Enter at most 500 groups."})
		}
		for _, m := range *in.Groups {
			if !validProviderGroup(m.ProviderGroup) {
				return httpapi.Invalid(map[string]string{"groups": "Enter the provider's group with 1 to 255 characters."})
			}
		}
	}
	if in.AdministratorGroups != nil {
		if len(*in.AdministratorGroups) > maxAdminGroups {
			return httpapi.Invalid(map[string]string{"administratorGroups": "Enter at most 100 groups."})
		}
		if slices.ContainsFunc(*in.AdministratorGroups, func(name string) bool { return !validProviderGroup(name) }) {
			return httpapi.Invalid(map[string]string{"administratorGroups": "Enter groups with 1 to 255 characters."})
		}
	}
	return nil
}

func readGroupMappings(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) ([]api.ProviderGroup, error) {
	rows, err := db.Query(ctx, `SELECT p.provider_group, g.group_id FROM provider_groups p JOIN groups g USING (group_id)
		ORDER BY lower(p.provider_group), p.provider_group, lower(g.name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (m api.ProviderGroup, err error) {
		return m, row.Scan(&m.ProviderGroup, &m.GroupId)
	})
}

package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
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

// LockAdministration makes other changes to accounts wait for this one.
func LockAdministration(ctx context.Context, tx pgx.Tx) error { return lockAdministration(ctx, tx) }

// Begin runs change in a transaction, and again if PostgreSQL ended it to
// resolve a deadlock. Changing several groups at once can cause one, because a
// change in a project locks the groups of two people one after the other.
func (s *Service) Begin(ctx context.Context, change func(pgx.Tx) error) error {
	for try := 1; ; try++ {
		err := pgx.BeginFunc(ctx, s.DB, change)
		if err == nil && s.Committed != nil {
			s.Committed()
		}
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
		if err := setAdministrator(ctx, tx, id, admin); err != nil {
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

// setAdministrator makes someone an administrator because of a provider's group,
// or gives them back the role that they had before. Owners stay owners.
func setAdministrator(ctx context.Context, tx pgx.Tx, id int64, admin bool) error {
	sql := "UPDATE users SET role = 200, kept_role = role WHERE user_id = $1 AND role > 200"
	if !admin {
		// Someone who was made an administrator by hand becomes a member.
		sql = "UPDATE users SET role = coalesce(kept_role, 400), kept_role = NULL WHERE user_id = $1 AND role = 200"
	}
	_, err := tx.Exec(ctx, sql, id)
	return err
}

var errNotManaged = httpapi.Fail(http.StatusForbidden, "Only someone who manages a group can connect it to a provider, or change that.")

// mapGroups saves the parts of the settings about groups that were sent.
// The caller holds lockAdministration.
func (o *openID) mapGroups(ctx context.Context, tx pgx.Tx, u User, in api.SignInChange) error {
	if err := connectGroups(ctx, tx, u, in); err != nil {
		return err
	}
	if in.AdministratorGroups != nil {
		admins := append([]string{}, *in.AdministratorGroups...)
		slices.Sort(admins)
		if _, err := tx.Exec(ctx, "UPDATE sign_in_settings SET administrator_groups = $1", slices.Compact(admins)); err != nil {
			return err
		}
		if len(admins) == 0 {
			// Nobody is an administrator because of a group any more.
			if _, err := tx.Exec(ctx, "UPDATE users SET role = kept_role, kept_role = NULL WHERE kept_role IS NOT NULL"); err != nil {
				return err
			}
		}
	}
	// Sessions that began before must not outlast the ones that begin now.
	var limited bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM provider_groups) OR administrator_groups <> '{}'
		FROM sign_in_settings`).Scan(&limited)
	if err != nil || !limited {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE sessions SET expires_at = least(expires_at, $1) WHERE issuer IS NOT NULL`,
		time.Now().Add(groupSessionLife))
	if err != nil {
		return err
	}
	// Wake live requests so they pick up the earlier end, even on another server.
	_, err = tx.Exec(ctx, `WITH shortened AS (
		UPDATE api_tokens SET group_limited = true
		WHERE provider_signed_in_at IS NOT NULL AND NOT group_limited RETURNING user_id
	), saved AS (
		INSERT INTO events (kind, people) SELECT 'access', array_agg(DISTINCT user_id)
		FROM shortened HAVING count(*) > 0 RETURNING 1
	) SELECT pg_notify('whisperwell_saved', '') FROM saved`)
	return err
}

// connectGroups saves which groups a provider manages, and which provider. Whoever
// changes that for a group could get into it that way, so they have to manage it.
func connectGroups(ctx context.Context, tx pgx.Tx, u User, in api.SignInChange) error {
	names, ids := []string{}, []int64{}
	if in.Groups != nil {
		for _, m := range *in.Groups {
			names, ids = append(names, m.ProviderGroup), append(ids, m.GroupId)
		}
	}
	// The groups whose connection changes, and those among them that lose their
	// people: they are connected only now, another provider decides, or a name at
	// the provider that let people in doesn't any more.
	var changed, begun []int64
	err := tx.QueryRow(ctx, `WITH wanted AS (
			SELECT * FROM unnest($1::text[], $2::bigint[]) AS w(provider_group, group_id) WHERE $3
			UNION SELECT provider_group, group_id FROM provider_groups WHERE NOT $3
		), other AS (SELECT groups_provider <> coalesce($4, groups_provider) AS provider FROM sign_in_settings)
		SELECT ARRAY(SELECT DISTINCT group_id FROM (SELECT *, true AS found FROM wanted) w
				FULL JOIN (SELECT *, true AS found FROM provider_groups) p USING (provider_group, group_id)
				WHERE w.found IS NULL OR p.found IS NULL OR (SELECT provider FROM other)),
			ARRAY(SELECT DISTINCT group_id FROM wanted WHERE (SELECT provider FROM other)
				OR group_id NOT IN (SELECT group_id FROM provider_groups)
				OR group_id IN (SELECT group_id FROM provider_groups WHERE (provider_group, group_id) NOT IN (SELECT provider_group, group_id FROM wanted)))`,
		names, ids, in.Groups != nil, in.GroupsProvider).Scan(&changed, &begun)
	if err != nil {
		return err
	}
	var usable, managed bool
	err = tx.QueryRow(ctx, `SELECT
		NOT EXISTS (SELECT FROM unnest($1::bigint[]) AS i(id) WHERE NOT EXISTS (SELECT FROM groups g WHERE g.group_id = id AND g.name IS NOT NULL
			AND NOT g.system AND NOT g.deactivated AND NOT EXISTS (SELECT FROM group_groups s WHERE s.group_id = id))),
		NOT EXISTS (SELECT FROM unnest($2::bigint[]) AS i(id) WHERE NOT manages_group($3, id))`, begun, changed, u.ID).Scan(&usable, &managed)
	if err != nil {
		return err
	}
	if !usable {
		return httpapi.Invalid(map[string]string{"groups": "Choose active groups that exist, aren't built in and have no groups inside."})
	}
	if !managed {
		return errNotManaged
	}
	// The page warns about each group that loses people. It may have been open for a
	// while. People who are deactivated count, because they would come back to the group.
	warned := []int64{}
	if in.EmptiedGroups != nil {
		warned = *in.EmptiedGroups
	}
	var surprise bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM group_members WHERE group_id = ANY($1) AND group_id <> ALL($2))", begun, warned).Scan(&surprise); err != nil {
		return err
	}
	if surprise {
		return httpapi.Invalid(map[string]string{"emptiedGroups": "List every group that loses its people."})
	}
	// Someone whom the provider doesn't know would stay in the group forever. The
	// others come back when they next sign in.
	if _, err := tx.Exec(ctx, "DELETE FROM group_members WHERE group_id = ANY($1)", begun); err != nil {
		return err
	}
	if in.Groups != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM provider_groups WHERE (provider_group, group_id) NOT IN
			(SELECT * FROM unnest($1::text[], $2::bigint[]))`, names, ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO provider_groups (provider_group, group_id)
			SELECT * FROM unnest($1::text[], $2::bigint[]) ON CONFLICT DO NOTHING`, names, ids); err != nil {
			return err
		}
	}
	if in.GroupsProvider != nil {
		_, err = tx.Exec(ctx, "UPDATE sign_in_settings SET groups_provider = $1", *in.GroupsProvider)
	}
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

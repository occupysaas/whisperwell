package auth

import (
	"context"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/audit"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

const maxDomains = 100

var errNoPasswords = httpapi.Fail(403, "Passwords are turned off. Sign in through your provider.")

// AllowPasswords is the way back in when the provider no longer works.
func AllowPasswords(ctx context.Context, db *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := audit.Record(ctx, tx, 0, "cli"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE sign_in_settings SET passwords = true")
		return err
	})
}

// passwordsAllowed also keeps the setting from changing until tx ends.
func passwordsAllowed(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) error {
	var on bool
	err := tx.QueryRow(ctx, "SELECT passwords FROM sign_in_settings FOR SHARE").Scan(&on)
	if err == nil && !on {
		return errNoPasswords
	}
	return err
}

// viaProvider says whether the request's session began at one of the providers that
// are set up now, and the account can still sign in there.
func (o *openID) viaProvider(ctx context.Context, r *http.Request) (bool, error) {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return false, nil
	}
	var is bool
	err = o.accounts.DB.QueryRow(ctx, `SELECT EXISTS (SELECT FROM sessions JOIN oidc_links USING (user_id, issuer)
		WHERE token_hash = $1 AND issuer = ANY($2) AND expires_at > now())`,
		hashSecret(cookie.Value), o.issuers()).Scan(&is)
	return is, err
}

func (o *openID) getSettings(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator() {
		return adminOnly
	}
	out := api.SignInSettings{}
	err := o.accounts.DB.QueryRow(r.Context(), "SELECT passwords, administrator_groups, groups_provider FROM sign_in_settings").Scan(&out.Passwords, &out.AdministratorGroups, &out.GroupsProvider)
	if err != nil {
		return err
	}
	if out.Providers, err = o.about(r.Context()); err != nil {
		return err
	}
	rows, err := o.accounts.DB.Query(r.Context(), "SELECT domain, provider FROM account_domains ORDER BY domain, provider")
	if err != nil {
		return err
	}
	if out.AccountDomains, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.AccountDomain]); err != nil {
		return err
	}
	if out.Groups, err = readGroupMappings(r.Context(), o.accounts.DB); err != nil {
		return err
	}
	if out.ViaProvider, err = o.viaProvider(r.Context(), r); err != nil {
		return err
	}
	httpapi.JSON(w, 200, out)
	return nil
}

// about says how each provider is set up, and what was wrong with its groups in the
// last week.
func (o *openID) about(ctx context.Context) ([]api.ProviderSettings, error) {
	all := []api.ProviderSettings{}
	for _, p := range o.providers {
		all = append(all, api.ProviderSettings{Id: p.ID, Name: p.Name, GroupsClaim: p.GroupsClaim, SignOut: p.SignOut == "true"})
	}
	rows, err := o.accounts.DB.Query(ctx, "SELECT provider, problem, at FROM group_problems WHERE at > now() - interval '7 days'")
	if err != nil {
		return nil, err
	}
	var id string
	var problem api.ProviderSettingsGroupsProblem
	var at time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &problem, &at}, func() error {
		for i := range all {
			if all[i].Id == id {
				what, when := problem, at
				all[i].GroupsProblem, all[i].GroupsProblemAt = &what, &when
			}
		}
		return nil
	})
	return all, err
}

func (o *openID) changeSettings(w http.ResponseWriter, r *http.Request, u User) error {
	if !u.Administrator() {
		return adminOnly
	}
	body, err := httpapi.Read[api.SignInChange](w, r)
	if err != nil {
		return err
	}
	var domains, providers []string
	for _, d := range body.AccountDomains {
		domain := strings.TrimSpace(d.Domain)
		if !validDomain(domain) {
			return httpapi.Invalid(map[string]string{"accountDomains": "Enter domains such as example.com."})
		}
		domains = append(domains, domain)
		providers = append(providers, d.Provider)
	}
	if err := checkGroups(body); err != nil {
		return err
	}
	ctx := r.Context()
	via, err := o.viaProvider(ctx, r)
	if err != nil {
		return err
	}
	err = o.accounts.Administer(ctx, u, func(tx pgx.Tx, u User) error {
		// The lock also waits for sign-ins with a password that already began.
		var had bool
		if err := tx.QueryRow(ctx, "SELECT passwords FROM sign_in_settings FOR UPDATE").Scan(&had); err != nil {
			return err
		}
		if had && !body.Passwords {
			// Whoever turns passwords off has just shown that the provider works.
			if !via {
				return httpapi.Fail(409, "Sign in through the provider first, to be sure that it works.")
			}
			if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE issuer IS NULL"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE users SET reset_hash = NULL, reset_until = NULL WHERE reset_hash IS NOT NULL"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "DELETE FROM password_requests"); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE sign_in_settings SET passwords = $1", body.Passwords); err != nil {
			return err
		}
		if err := o.checkProviders(ctx, tx, body.AccountDomains, body.GroupsProvider); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM account_domains"); err != nil {
			return err
		}
		added, err := tx.Exec(ctx, `INSERT INTO account_domains (domain, provider)
			SELECT DISTINCT lower(domain), provider FROM unnest($1::text[], $2::text[]) AS d(domain, provider)`, domains, providers)
		if err != nil {
			return err
		}
		if added.RowsAffected() > maxDomains {
			return httpapi.Invalid(map[string]string{"accountDomains": "Enter at most 100 domains."})
		}
		if err := o.mapGroups(ctx, tx, u, body); err != nil {
			return err
		}
		if err := o.ownerLeft(ctx, tx); err == ErrLastOwner {
			return httpapi.Invalid(map[string]string{"passwords": "An owner has to be able to sign in without a password first."})
		} else if err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// checkProviders refuses IDs that nobody has. One that the settings already name
// may stay, so that they can be saved while a provider isn't set up.
func (o *openID) checkProviders(ctx context.Context, tx pgx.Tx, domains []api.AccountDomain, groups *string) error {
	known := []string{}
	if err := tx.QueryRow(ctx, "SELECT ARRAY(SELECT provider FROM account_domains UNION SELECT groups_provider FROM sign_in_settings)").Scan(&known); err != nil {
		return err
	}
	for _, p := range o.providers {
		known = append(known, p.ID)
	}
	if groups != nil && !slices.Contains(known, *groups) {
		return httpapi.Invalid(map[string]string{"groupsProvider": "Choose a provider that is set up."})
	}
	for _, d := range domains {
		if !slices.Contains(known, d.Provider) {
			return httpapi.Invalid(map[string]string{"accountDomains": "Choose a provider that is set up."})
		}
	}
	return nil
}

// domainTrust says if the settings list the address's domain, and if they trust
// the provider with it.
func domainTrust(ctx context.Context, tx pgx.Tx, email, provider string) (listed, trusted bool, err error) {
	domain := email[strings.LastIndexByte(email, '@')+1:]
	err = tx.QueryRow(ctx, "SELECT count(*) > 0, coalesce(bool_or(provider = $2), false) FROM account_domains WHERE domain = lower($1)", domain, provider).Scan(&listed, &trusted)
	return listed, trusted, err
}

func validDomain(d string) bool {
	if len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	a, err := mail.ParseAddress("someone@" + d)
	return err == nil && a.Address == "someone@"+d && !strings.ContainsAny(d, "[]@*")
}

// accountName is what the provider calls someone, or else what their inviter did.
func accountName(person *identity, invited string) string {
	for _, name := range []string{person.name, invited, person.email[:strings.LastIndexByte(person.email, '@')]} {
		if name = cleanName(name); name != "" {
			return name
		}
	}
	return "?" // an address such as *@example.com
}

// newAccount makes an account for someone whose verified address is in a domain
// that the provider is trusted with. It finds no rows if the address can't be
// used, or if another request has just made the account.
func newAccount(ctx context.Context, tx pgx.Tx, person *identity) (id int64, err error) {
	a, err := mail.ParseAddress(person.email)
	if err != nil || a.Address != person.email {
		return 0, pgx.ErrNoRows
	}
	err = tx.QueryRow(ctx, `INSERT INTO users (email, display_name, password_hash)
		VALUES ($1, $2, '') ON CONFLICT DO NOTHING RETURNING user_id`, person.email, accountName(person, "")).Scan(&id)
	if err != nil {
		return id, err
	}
	return id, startAccount(ctx, tx, id)
}

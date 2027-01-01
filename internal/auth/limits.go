package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

// Wrong passwords that are allowed within attemptWindow. It starts with the
// first one and doesn't get longer, so nobody waits for more than that.
const (
	attemptWindow = 15 * time.Minute
	// maxHere is for one account from one network, or in one known browser.
	maxHere = 10
	// maxNetwork is for all accounts from one network.
	maxNetwork = 100
	// maxAccount is for one account from all networks and unknown browsers.
	maxAccount = 100
	// maxSecrets is for tokens and links from one network. Nobody can guess
	// them, so ones that work always do. It only stops what keeps on trying.
	maxSecrets = 100

	knownCookie = "whisperwell_known"
	knownLife   = 365 * 24 * time.Hour
	maxKnown    = 50 // browsers for each account
)

var errTooMany = httpapi.Fail(http.StatusTooManyRequests, "Too many attempts. Try again later.")

type counter struct {
	key []byte
	max int
}

func count(max int, parts ...string) counter {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return counter{sum[:], max}
}

// trial is a password that is about to be checked. It counts as wrong until
// right is called, so that many requests at once can't slip through.
type trial struct {
	s        *Service
	counters []counter
}

// try counts an attempt to use the password of email, or answers 429 with
// Retry-After. signedIn is for someone who enters their password once more.
func (s *Service) try(w http.ResponseWriter, r *http.Request, email string, signedIn bool) (*trial, error) {
	ctx := r.Context()
	network := s.network(r)
	t := &trial{s: s}
	var account int64
	var folded string
	err := s.DB.QueryRow(ctx, `SELECT lower($1::text), coalesce((SELECT user_id FROM users WHERE email_matches(email, $1)), 0)`, email).Scan(&folded, &account)
	if err != nil {
		return nil, err
	}
	browser, err := s.knownBrowser(r, account)
	if err != nil {
		return nil, err
	}
	switch {
	case browser != "":
		t.counters = []counter{count(maxHere, "browser", folded, browser)}
	case signedIn:
		t.counters = []counter{count(maxHere, "signed in", folded)}
	default:
		if network != "" {
			t.counters = []counter{count(maxHere, "here", folded, network), count(maxNetwork, "network", network)}
		}
		t.counters = append(t.counters, count(maxAccount, "account", folded))
	}
	return t, s.take(w, r, t.counters, account, network)
}

// take adds one to each counter, and stops at the first one that is full. Then
// the ones after it stay as they are: one network can't use up the attempts of
// all others for an account.
func (s *Service) take(w http.ResponseWriter, r *http.Request, counters []counter, account int64, network string) error {
	ctx := r.Context()
	wait := 0
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		wait = 0
		fresh := false
		for _, c := range counters {
			var failures, left int
			err := tx.QueryRow(ctx, `INSERT INTO sign_in_attempts AS a (key, failures, since) VALUES ($1, 1, now())
				ON CONFLICT (key) DO UPDATE SET failures = CASE WHEN a.since > now() - $2::interval THEN least(a.failures, 1000000) + 1 ELSE 1 END,
					since = CASE WHEN a.since > now() - $2::interval THEN a.since ELSE now() END
				RETURNING failures, greatest(1, ceil(extract(epoch FROM since + $2::interval - now())))::int`, c.key, attemptWindow).Scan(&failures, &left)
			if err != nil {
				return err
			}
			fresh = fresh || failures == 1
			if failures <= c.max {
				continue
			}
			wait = left
			if failures == c.max+1 {
				if err := logLimit(ctx, tx, account, network); err != nil {
					return err
				}
			}
			break
		}
		// Each new one makes room, so that they don't pile up. Only after the last counter,
		// or two attempts could wait for each other.
		if fresh {
			return forgetAttempts(ctx, tx)
		}
		return nil
	})
	if err != nil || wait == 0 {
		return err
	}
	w.Header().Set("Retry-After", strconv.Itoa(wait))
	return errTooMany
}

// logLimit adds one entry to the administration log, not one for each attempt.
func logLimit(ctx context.Context, tx pgx.Tx, account int64, network string) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit_entries (actor, actor_name, origin, category, action, object_type, object_id, object_name, changes)
		SELECT '', '', 'api', 'signIn', 'limited', CASE WHEN $1::bigint = 0 THEN 'network' ELSE 'users' END, coalesce(nullif($1, 0)::text, ''),
			coalesce((SELECT audit_label(display_name) FROM users WHERE user_id = $1), ''),
			CASE WHEN $2 = '' THEN '[]' ELSE jsonb_build_array(jsonb_build_object('fieldName', 'network', 'changedTo', $2::text)) END`, account, network)
	return err
}

// right takes the attempt back.
func (t *trial) right(ctx context.Context) error {
	return pgx.BeginFunc(ctx, t.s.DB, func(tx pgx.Tx) error {
		for i, c := range t.counters {
			sql := "UPDATE sign_in_attempts SET failures = greatest(failures - 1, 0) WHERE key = $1"
			if i == 0 && c.max == maxHere {
				sql = "DELETE FROM sign_in_attempts WHERE key = $1"
			}
			if _, err := tx.Exec(ctx, sql, c.key); err != nil {
				return err
			}
		}
		return forgetAttempts(ctx, tx)
	})
}

// forgetAttempts deletes counts that are over.
func forgetAttempts(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `DELETE FROM sign_in_attempts WHERE key IN (SELECT key FROM sign_in_attempts
		WHERE since < now() - $1::interval ORDER BY since LIMIT 1000 FOR UPDATE SKIP LOCKED)`, attemptWindow)
	return err
}

// change runs do in a transaction. do returns errCurrent if u, who is signed in,
// didn't enter their password correctly, and that counts as an attempt.
func (s *Service) change(w http.ResponseWriter, r *http.Request, u User, password string, do func(pgx.Tx) error) error {
	if password == "" { // forgotten, or not needed
		return pgx.BeginFunc(r.Context(), s.DB, do)
	}
	attempt, err := s.try(w, r, u.Email, true)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(r.Context(), s.DB, do)
	if err == errCurrent {
		return err
	}
	return errors.Join(err, attempt.right(r.Context()))
}

// wrongSecret answers a token or link that doesn't work: with refusal, or with
// 429 if there were many from this network.
func (s *Service) wrongSecret(w http.ResponseWriter, r *http.Request, refusal error) error {
	network := s.network(r)
	if network == "" {
		return refusal
	}
	if err := s.take(w, r, []counter{count(maxSecrets, "secret", network)}, 0, network); err != nil {
		return err
	}
	return refusal
}

func (s *Service) knownBrowser(r *http.Request, account int64) (string, error) {
	cookie, err := r.Cookie(knownCookie)
	if err != nil || account == 0 {
		return "", nil
	}
	var known bool
	err = s.DB.QueryRow(r.Context(), "SELECT EXISTS (SELECT FROM known_browsers WHERE user_id = $1 AND hash = $2 AND used > now() - $3::interval)",
		account, hashSecret(cookie.Value), knownLife).Scan(&known)
	if !known {
		return "", err
	}
	return cookie.Value, err
}

// remember makes this browser a known one for account. People who share it
// share the cookie.
func (s *Service) remember(w http.ResponseWriter, r *http.Request, account int64) error {
	secret := newSecret()
	if cookie, err := r.Cookie(knownCookie); err == nil && len(cookie.Value) == len(secret) {
		var mine bool // one that this server made, and not someone else's idea
		if err := s.DB.QueryRow(r.Context(), "SELECT EXISTS (SELECT FROM known_browsers WHERE hash = $1)", hashSecret(cookie.Value)).Scan(&mine); err != nil {
			return err
		}
		if mine {
			secret = cookie.Value
		}
	}
	batch := &pgx.Batch{}
	batch.Queue(`INSERT INTO known_browsers (user_id, hash) VALUES ($1, $2)
		ON CONFLICT (hash, user_id) DO UPDATE SET used = now()`, account, hashSecret(secret))
	batch.Queue(`DELETE FROM known_browsers WHERE user_id = $1 AND (used < now() - $2::interval
		OR hash IN (SELECT hash FROM known_browsers WHERE user_id = $1 ORDER BY used DESC, hash OFFSET $3))`, account, knownLife, maxKnown)
	if err := s.DB.SendBatch(r.Context(), batch).Close(); err != nil {
		return err
	}
	http.SetCookie(w, s.cookie(r, knownCookie, secret, int(knownLife.Seconds())))
	return nil
}

var warnProxy sync.Once

// network returns where r comes from: an IPv4 address, or the /64 of an IPv6
// address, because one customer usually has all of it. It is empty if a proxy
// that WHISPERWELL_PROXIES doesn't name hides it. Then only the limits for accounts count.
func (s *Service) network(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	hops := r.Header.Values("X-Forwarded-For")
	if !s.proxy(ip) {
		if len(hops) > 0 && (ip.Unmap().IsPrivate() || ip.IsLoopback()) {
			warnProxy.Do(func() {
				slog.Warn("a proxy hides where requests come from, so sign-in is limited only for each account. Name its network in WHISPERWELL_PROXIES", "proxy", ip.Unmap().String())
			})
			return ""
		}
		return networkOf(ip)
	}
	// Each proxy adds the address that it got the request from at the end. What
	// comes before the first address that isn't a proxy can be made up.
	addresses := strings.Split(strings.Join(hops, ","), ",")
	for i := len(addresses) - 1; i >= 0; i-- {
		ip, err = netip.ParseAddr(strings.TrimSpace(addresses[i]))
		if err != nil {
			return ""
		}
		if !s.proxy(ip) {
			break
		}
	}
	return networkOf(ip)
}

func (s *Service) proxy(ip netip.Addr) bool {
	for _, p := range s.Proxies {
		if p.Contains(ip.Unmap().WithZone("")) {
			return true
		}
	}
	return false
}

func networkOf(ip netip.Addr) string {
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	p, _ := ip.Prefix(64)
	return p.String()
}

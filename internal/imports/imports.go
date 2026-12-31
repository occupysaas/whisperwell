package imports

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/files"
)

// Import is one from Zulip.
type Import struct {
	DB    *pgxpool.Pool
	Files *files.Service
	// Folder is what Zulip's export command made, unpacked.
	Folder string
	// Owner is the email address of who gets the password. Without one it's the first owner.
	Owner string
	// Password asks for that password.
	Password func(address string) (string, error)
	Out      io.Writer

	x     *export
	lock  uint32 // the process in PostgreSQL that holds the lock
	step  int
	state state
	base
	stopAfter int // for tests: how many steps to do now, or 0 for all
}

// state is saved after each step.
type state struct {
	// Groups are our numbers of Zulip's groups.
	Groups map[int64]int64 `json:"groups"`
	// Saved is how many rows there have to be in the end, by kind.
	Saved map[string]int64 `json:"saved"`
	// Owner is the person who got the password.
	Owner int64 `json:"owner"`
	// Left is what doesn't come along, and how often.
	Left map[string]int64 `json:"left"`
}

func (s *state) leave(what string, n int) {
	if n > 0 {
		s.Left[what] += int64(n)
	}
}

type step struct {
	name string
	do   func(context.Context, pgx.Tx) error
}

// Unfinished says whether an import began and hasn't ended. The server doesn't start then.
func Unfinished(ctx context.Context, db *pgxpool.Pool) (yes bool, err error) {
	err = db.QueryRow(ctx, "SELECT EXISTS (SELECT FROM imports WHERE finished_at IS NULL)").Scan(&yes)
	return yes, err
}

// Run does all steps that aren't done yet.
func (i *Import) Run(ctx context.Context) error {
	x, err := open(i.Folder)
	if x != nil {
		defer x.close()
	}
	if err != nil {
		return err
	}
	i.x = x
	mark, err := x.fingerprint()
	if err != nil {
		return err
	}
	// One import at a time, until this ends.
	conn, err := i.DB.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() {
		// Before this returns, so that the next try can begin at once.
		ending := context.WithoutCancel(ctx)
		if _, err := conn.Exec(ending, "SELECT pg_advisory_unlock_all()"); err != nil {
			_ = conn.Conn().Close(ending)
		}
		conn.Release()
	}()
	i.lock = conn.Conn().PgConn().PID()
	var first bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtext('import'))").Scan(&first); err != nil {
		return err
	}
	if !first {
		return errors.New("another import is running")
	}
	if err := i.begin(ctx, mark); err != nil {
		return err
	}
	if err := i.learn(); err != nil {
		return err
	}
	hash := ""
	if i.step == 0 {
		defer func() {
			if i.step == 0 { // nothing is there yet, so the database stays free for something else
				_, _ = i.DB.Exec(context.WithoutCancel(ctx), "DELETE FROM imports WHERE step = 0")
			}
		}()
		// From now on no server starts.
		if err := i.mark(ctx, mark); err != nil {
			return err
		}
		if hash, err = i.ownerPassword(); err != nil {
			return err
		}
	}
	steps := []step{
		{"people, groups and channels", func(ctx context.Context, tx pgx.Tx) error { return i.organization(ctx, tx, hash) }},
		{"files", i.files},
	}
	for _, name := range x.messages {
		steps = append(steps, step{name, func(ctx context.Context, tx pgx.Tx) error { return i.messages(ctx, tx, name) }})
	}
	steps = append(steps, step{"reactions, polls and links to files", i.details}, step{"what is unread, and who may read what", i.reading},
		step{"counting", i.finish})
	if i.step > 0 {
		i.say("Going on after step %d of %d.", i.step, len(steps))
	}
	for done := 0; i.step < len(steps); done++ {
		if i.stopAfter > 0 && done == i.stopAfter {
			return nil
		}
		s := steps[i.step]
		i.say("Step %d of %d: %s", i.step+1, len(steps), s.name)
		err := pgx.BeginFunc(ctx, i.DB, func(tx pgx.Tx) error {
			if err := s.do(ctx, tx); err != nil {
				return err
			}
			done, err := tx.Exec(ctx, "UPDATE imports SET step = $1, state = $2, finished_at = CASE WHEN $3 THEN clock_timestamp() END WHERE step = $1 - 1", i.step+1, i.state, i.step+1 == len(steps))
			if err == nil && done.RowsAffected() != 1 {
				err = errors.New("another import is running")
			}
			return err
		})
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		i.step++
	}
	i.report()
	return nil
}

func (i *Import) say(format string, values ...any) { _, _ = fmt.Fprintf(i.Out, format+"\n", values...) }

// mark says in the database that an import began. A server looks for that when it starts, so
// afterwards there can't be one that connected in the meantime.
func (i *Import) mark(ctx context.Context, fingerprint string) error {
	_, err := i.DB.Exec(ctx, `INSERT INTO imports (fingerprint) VALUES ($1)
		ON CONFLICT (one) DO UPDATE SET fingerprint = excluded.fingerprint WHERE imports.step = 0`, fingerprint)
	if err != nil {
		return err
	}
	return i.alone(ctx)
}

// alone makes sure that no server or other import uses the database.
func (i *Import) alone(ctx context.Context) error {
	var others int
	err := i.DB.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND backend_type = 'client backend'
		AND pid <> ALL ($1) AND pid <> pg_backend_pid()`, i.ownConnections(ctx)).Scan(&others)
	if err != nil {
		return err
	}
	if others > 0 {
		return errors.New("another program is connected to this database. Stop the server first, and close other connections")
	}
	return nil
}

// begin finds out whether this import may begin or go on.
func (i *Import) begin(ctx context.Context, mark string) error {
	if err := i.alone(ctx); err != nil {
		return err
	}
	i.state = state{Groups: map[int64]int64{}, Saved: map[string]int64{}, Left: map[string]int64{}}
	var before string
	var finished bool
	err := i.DB.QueryRow(ctx, "SELECT fingerprint, step, state, finished_at IS NOT NULL FROM imports").Scan(&before, &i.step, &i.state, &finished)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	case finished:
		return errors.New("this database has an import already, and it's finished")
	case i.step == 0: // it was stopped before anything was there
	case before != mark:
		return errors.New("an import of another export began here. Go on with that one, or begin again with an empty database")
	default:
		return nil
	}
	var used bool
	if err := i.DB.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE server_bot IS NULL) OR EXISTS (SELECT FROM messages)").Scan(&used); err != nil {
		return err
	}
	if used {
		return errors.New("this server is in use already. An import needs an empty database")
	}
	return nil
}

// ownConnections are those of our pool, which don't count as somebody else's.
func (i *Import) ownConnections(ctx context.Context) []int32 {
	pids := []int32{int32(i.lock)}
	for _, c := range i.DB.AcquireAllIdle(ctx) {
		pids = append(pids, int32(c.Conn().PgConn().PID()))
		c.Release()
	}
	return pids
}

// fingerprint tells one export from another.
func (x *export) fingerprint() (string, error) {
	h := sha256.New()
	for _, name := range append([]string{"realm", "attachment"}, x.messages...) {
		f, err := x.root.Open(name + ".json")
		if err != nil {
			return "", err
		}
		_, err = io.Copy(h, f)
		_ = f.Close()
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (i *Import) ownerPassword() (string, error) {
	password, err := i.Password(i.owner.email)
	if err != nil {
		return "", fmt.Errorf("read the password: %w", err)
	}
	if !auth.GoodPassword(password) {
		return "", errors.New("the password must have at least 12 and at most 128 characters")
	}
	return auth.HashPassword(password), nil
}

// quietly turns the triggers of tables off, which tell people, count and lock for each row.
// What they would do is done by the steps. Others never see it, as the tables stay locked.
func quietly(ctx context.Context, tx pgx.Tx, tables []string, do func() error) error {
	for _, change := range []string{"DISABLE", "ENABLE"} {
		if change == "ENABLE" {
			if err := do(); err != nil {
				return err
			}
		}
		for _, t := range tables {
			if _, err := tx.Exec(ctx, "ALTER TABLE "+pgx.Identifier{t}.Sanitize()+" "+change+" TRIGGER USER"); err != nil {
				return err
			}
		}
	}
	return nil
}

// table collects rows, and saves them in one go.
type table struct {
	name    string
	columns []string
	rows    [][]any
}

func into(name, columns string) *table { return &table{name: name, columns: strings.Fields(columns)} }

func (t *table) add(values ...any) { t.rows = append(t.rows, values) }

func (t *table) save(ctx context.Context, tx pgx.Tx) error {
	if len(t.rows) == 0 {
		return nil
	}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{t.name}, t.columns, pgx.CopyFromRows(t.rows))
	t.rows = t.rows[:0]
	if err != nil {
		return fmt.Errorf("save %s: %w", t.name, private(err))
	}
	return nil
}

func saveAll(ctx context.Context, tx pgx.Tx, tables ...*table) error {
	for _, t := range tables {
		if err := t.save(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}

func (i *Import) report() {
	i.say("\nDone. This is in the database now, as many as in the export:")
	names := make([]string, 0, len(i.state.Saved))
	for name := range i.state.Saved {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		i.say("  %10d  %s", i.state.Saved[name], name)
	}
	if len(i.state.Left) > 0 {
		i.say("\nThis didn't come along, or not as it was:")
		names = names[:0]
		for name := range i.state.Left {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			i.say("  %10d  %s", i.state.Left[name], name)
		}
	}
	i.say("\n%s can sign in with the password now. Everyone else asks for a new password on the sign-in page,", i.owner.email)
	i.say("which needs email, or signs in through a provider. Bots need new keys. Now start the server.")
}

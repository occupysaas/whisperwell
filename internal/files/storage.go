package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	movePause  = 5 * time.Second
	moveRetry  = 30 * time.Second
	sweepPause = time.Hour
	// keepDays is how long an object stays after its file goes, when no
	// number is set.
	keepDays = 7
)

// keep is how many days objects stay after their files go.
func (s *Service) keep() int {
	if s.KeepDays <= 0 {
		return keepDays
	}
	return s.KeepDays
}

// Run forgets uploads that never finished until ctx ends. With a bucket it also
// moves files there and deletes objects that waited long enough.
func (s *Service) Run(ctx context.Context) {
	var all sync.WaitGroup
	all.Go(func() { keepLooking(ctx, sweepPause, sweepPause, "unfinished uploads were not deleted", s.Forget) })
	all.Go(func() { keepLooking(ctx, movePause, moveRetry, "files were not moved to storage", s.MoveDue) })
	all.Go(func() { keepLooking(ctx, sweepPause, sweepPause, "old objects were not deleted from storage", s.Sweep) })
	all.Go(func() { keepLooking(ctx, sweepPause, sweepPause, "old unused files were not deleted", s.SweepUnused) })
	all.Wait()
}

// Forget deletes uploads that never finished and got nothing for a day, because
// their server stopped.
func (s *Service) Forget(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM files WHERE created_at IS NULL AND started_at < now() - interval '1 day'")
	return err
}

// keepLooking calls work at once and then every pause until ctx ends. After an
// error it waits longer.
func keepLooking(ctx context.Context, pause, afterError time.Duration, what string, work func(context.Context) error) {
	wait := time.Duration(0)
	for {
		if wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		if err := work(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error(what, "error", err)
			wait = afterError
			continue
		}
		wait = pause
	}
}

// MoveDue moves complete files that are still in the database to storage,
// oldest first. It stops at the first file that can't be moved, to try again
// later, and returns its error.
func (s *Service) MoveDue(ctx context.Context) error {
	if s.Store == nil {
		return nil
	}
	for ctx.Err() == nil {
		moved, err := s.moveOne(ctx)
		if err != nil {
			return err
		}
		if !moved {
			return nil
		}
	}
	return ctx.Err()
}

// moveOne claims the oldest file that still needs moving and moves it.
func (s *Service) moveOne(ctx context.Context) (bool, error) {
	rows, err := s.DB.Query(ctx, `SELECT id FROM files
		WHERE created_at IS NOT NULL AND storage_key IS NULL
		-- An export can be too large for the memory. It stays here for its week, and is gone after it.
		AND NOT EXISTS (SELECT FROM exports e WHERE e.file_id = files.id)
		ORDER BY created_at, id LIMIT 20`)
	if err != nil {
		return false, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		pooled, err := s.DB.Acquire(ctx)
		if err != nil {
			return false, err
		}
		conn := pooled.Hijack()
		var locked bool
		// 712406 is the first key of this lock.
		err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(712406, hashtext($1))", strconv.FormatInt(id, 10)).Scan(&locked)
		if err != nil {
			_ = conn.Close(context.Background())
			return false, err
		}
		if !locked {
			_ = conn.Close(context.Background())
			continue
		}
		moved, err := s.moveFile(ctx, id)
		// Unlock even after cancellation, so that another server can take it.
		_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock(712406, hashtext($1))", strconv.FormatInt(id, 10))
		_ = conn.Close(context.Background())
		if err != nil {
			return false, err
		}
		if moved {
			return true, nil
		}
		// The file went or moved meanwhile; try the next one.
	}
	return false, nil
}

// moveFile moves one complete file to storage. It returns false if the file
// went away or was moved meanwhile.
func (s *Service) moveFile(ctx context.Context, id int64) (bool, error) {
	var size int64
	var kind string
	err := s.DB.QueryRow(ctx, `SELECT size, mime_type FROM files
		WHERE id = $1 AND created_at IS NOT NULL AND storage_key IS NULL`, id).Scan(&size, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	key, err := s.pendingObject(ctx, id, size, kind)
	if err != nil || key == "" {
		return false, err
	}
	data, ok, err := s.readPieces(ctx, id, size)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	if err := s.Store.Store(ctx, key, kind, size, bytes.NewReader(data)); err != nil {
		return false, err
	}
	got, found, err := s.Store.Size(ctx, key)
	if err != nil {
		return false, err
	}
	if !found || got != size {
		if found {
			_ = s.Store.Delete(ctx, key)
		}
		return false, fmt.Errorf("the object %q did not arrive with the file's %d bytes", key, size)
	}
	return s.finishMove(ctx, id, key)
}

// pendingObject returns the object made for a file's move, making one if the
// file has none yet. It returns an empty key if the file went away.
func (s *Service) pendingObject(ctx context.Context, id, size int64, kind string) (string, error) {
	var key string
	err := s.DB.QueryRow(ctx, `SELECT key FROM file_objects
		WHERE file_id = $1 AND orphaned_at IS NULL ORDER BY created_at, key LIMIT 1`, id).Scan(&key)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	key = rand.Text()
	_, err = s.DB.Exec(ctx, `INSERT INTO file_objects (key, file_id, size, content_type)
		VALUES ($1, $2, $3, $4)`, key, id, size, kind)
	if gone(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return key, nil
}

// readPieces reads every piece of a file. ok is false if the file went away.
func (s *Service) readPieces(ctx context.Context, id, size int64) (data []byte, ok bool, err error) {
	rows, err := s.DB.Query(ctx, `SELECT p.data FROM file_pieces p JOIN files a ON a.id = p.file_id
		WHERE p.file_id = $1 ORDER BY p.number`, id)
	if err != nil {
		return nil, false, err
	}
	var buf bytes.Buffer
	for rows.Next() {
		var piece []byte
		if err := rows.Scan(&piece); err != nil {
			return nil, false, err
		}
		buf.Write(piece)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if int64(buf.Len()) == size {
		return buf.Bytes(), true, nil
	}
	// The pieces went with the file, or they are not what its size says.
	var exists bool
	if err := s.DB.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM files WHERE id = $1)", id).Scan(&exists); err != nil {
		return nil, false, err
	}
	if !exists {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("the pieces of file %d add up to %d bytes, not %d", id, buf.Len(), size)
}

// finishMove records where the object is and deletes the file's pieces, in one
// transaction. It returns false if the file went away or moved meanwhile.
func (s *Service) finishMove(ctx context.Context, id int64, key string) (bool, error) {
	moved := false
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE files SET storage_key = $2
			WHERE id = $1 AND created_at IS NOT NULL AND storage_key IS NULL`, id, key)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		// The object must still belong to the file, or a later sweep could
		// delete it while the file names it.
		tag, err = tx.Exec(ctx, `UPDATE file_objects SET file_id = $2
			WHERE key = $1 AND file_id = $2 AND orphaned_at IS NULL`, key, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errors.New("the object for a file went away while it was moving")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM file_pieces WHERE file_id = $1`, id); err != nil {
			return err
		}
		moved = true
		return nil
	})
	return moved, err
}

// Sweep deletes objects that lost their file or never finished moving, once
// keep days have passed.
func (s *Service) Sweep(ctx context.Context) error {
	if s.Store == nil {
		return nil
	}
	for ctx.Err() == nil {
		done, err := s.sweepOne(ctx)
		if err != nil {
			return err
		}
		if !done {
			return nil
		}
	}
	return ctx.Err()
}

func (s *Service) sweepOne(ctx context.Context) (bool, error) {
	done := false
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var key string
		err := tx.QueryRow(ctx, `SELECT o.key FROM file_objects o
			WHERE (o.orphaned_at IS NOT NULL AND o.orphaned_at < now() - make_interval(days => $1))
			   OR (o.orphaned_at IS NULL AND o.created_at < now() - make_interval(days => $1)
			       AND NOT EXISTS (SELECT 1 FROM files a WHERE a.id = o.file_id AND a.storage_key = o.key))
			ORDER BY coalesce(o.orphaned_at, o.created_at), o.key
			LIMIT 1 FOR UPDATE OF o SKIP LOCKED`, s.keep()).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// The row goes first: if a file took the object in the meantime, the
		// database refuses, and the object stays.
		if _, err := tx.Exec(ctx, "DELETE FROM file_objects WHERE key = $1", key); err != nil {
			return err
		}
		if err := s.Store.Delete(ctx, key); err != nil {
			return err
		}
		done = true
		return nil
	})
	return done, err
}

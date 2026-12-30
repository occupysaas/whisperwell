package files

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/s3"
)

// MissingFile is a file that the database says is in storage, but that
// storage doesn't have.
type MissingFile struct {
	ID   int64
	Name string
	Key  string
}

// MissingFiles asks storage about every file that the database says is there.
// It returns the ones that are missing, and how many files it asked about.
func MissingFiles(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, store *s3.Client) (missing []MissingFile, total int, err error) {
	rows, err := db.Query(ctx, `SELECT id, name, storage_key FROM files
		WHERE storage_key IS NOT NULL ORDER BY id`)
	if err != nil {
		return nil, 0, err
	}
	var files []MissingFile
	for rows.Next() {
		var f MissingFile
		if err := rows.Scan(&f.ID, &f.Name, &f.Key); err != nil {
			return nil, 0, err
		}
		files = append(files, f)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	for _, f := range files {
		found, err := store.Exists(ctx, f.Key)
		if err != nil {
			return nil, 0, fmt.Errorf("ask storage about %q: %w", f.Key, err)
		}
		if !found {
			missing = append(missing, f)
		}
	}
	return missing, len(files), nil
}

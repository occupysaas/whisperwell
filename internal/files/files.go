// Package files stores files and decides who may open them. The bytes stay in
// PostgreSQL, or move to a bucket.
package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/s3"
)

// pieceSize is how much of a file is in memory at a time.
const pieceSize = 1 << 20

// Service stores files.
type Service struct {
	DB *pgxpool.Pool
	// Store is the bucket that files move to. Nil keeps them in the database.
	Store *s3.Client
	// KeepDays is how many days an object stays after its file is deleted. With 0
	// it is 7.
	KeepDays int
	// MaxMiB is the largest upload, in mebibytes. Nil means 100. A pointer to 0
	// turns uploads off.
	MaxMiB *int
	// QuotaMiB is how much every finished attachment may use together. Nil means
	// there is no limit.
	QuotaMiB *int
	// Saved is called after a change that programs should hear about. Nil means
	// nobody is listening.
	Saved func()
	// Auth finds the person a browser sent, for addresses outside the API.
	Auth *auth.Service

	choosing sync.Map // who is uploading a picture of themselves
}

var (
	// ErrBroken means that src ended with an error.
	ErrBroken = errors.New("the upload stopped")
	// ErrTooLarge means that src had more than the limit.
	ErrTooLarge = errors.New("the file is too large")
	// ErrMissing means that there is no such file.
	ErrMissing = errors.New("the file was not found")
)

// Add stores what src has, up to limit bytes, and returns the file's ID. Nothing
// is left of a file that didn't arrive.
func (s *Service) Add(ctx context.Context, user int64, name, declared string, src io.Reader, limit int64) (id int64, err error) {
	if id, err = s.Begin(ctx, user, name); err != nil {
		return 0, err
	}
	if err := s.Fill(ctx, id, declared, src, limit); err != nil {
		_, undone := s.DB.Exec(context.WithoutCancel(ctx), "DELETE FROM files WHERE id = $1", id)
		return 0, errors.Join(err, undone)
	}
	return id, nil
}

// Begin makes a file without anything in it. If nobody fills it, it's deleted later.
func (s *Service) Begin(ctx context.Context, user int64, name string) (id int64, err error) {
	err = s.DB.QueryRow(ctx, "INSERT INTO files (uploaded_by, name) VALUES ($1, $2) RETURNING id", user, cleanName(name)).Scan(&id)
	return id, err
}

// Fill stores what src has, up to limit bytes, in a new file. After an error, the caller deletes it.
func (s *Service) Fill(ctx context.Context, id int64, declared string, src io.Reader, limit int64) error {
	size, kind, err := s.writePieces(ctx, id, declared, src, limit)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, "UPDATE files SET size = $2, mime_type = $3, created_at = clock_timestamp() WHERE id = $1", id, size, kind)
	return err
}

// writePieces stores the bytes and returns how many there were and what kind they
// are. It leaves created_at empty, so an upload can still be thrown away.
func (s *Service) writePieces(ctx context.Context, id int64, declared string, src io.Reader, limit int64) (size int64, kind string, err error) {
	var piece bytes.Buffer
	for number := 0; ; number++ {
		piece.Reset()
		n, readErr := piece.ReadFrom(io.LimitReader(src, min(pieceSize, limit-size+1)))
		if readErr != nil {
			var too *http.MaxBytesError
			if errors.As(readErr, &too) {
				return 0, "", ErrTooLarge
			}
			return 0, "", errors.Join(ErrBroken, readErr)
		}
		if size += n; size > limit {
			return 0, "", ErrTooLarge
		}
		if number == 0 {
			kind = typeOf(piece.Bytes(), declared)
		}
		if n > 0 {
			// started_at becomes the time of the last piece, so a slow upload isn't
			// taken for one whose server stopped.
			if _, err := s.DB.Exec(ctx, "WITH alive AS (UPDATE files SET started_at = clock_timestamp() WHERE id = $1) INSERT INTO file_pieces (file_id, number, data) VALUES ($1, $2, $3)", id, number, piece.Bytes()); err != nil {
				return 0, "", err
			}
		}
		if n < pieceSize {
			return size, kind, nil
		}
	}
}

// Delete removes a file. Its object in the bucket stays for KeepDays.
func (s *Service) Delete(ctx context.Context, id int64) error {
	done, err := s.DB.Exec(ctx, "DELETE FROM files WHERE id = $1", id)
	if err == nil && done.RowsAffected() == 0 {
		return ErrMissing
	}
	return err
}

// gone reports whether err means that the file was deleted meanwhile.
func gone(err error) bool {
	var pg *pgconn.PgError
	return errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pg) && pg.Code == "23503"
}

// File is one that has arrived. Reading it loads a piece at a time.
type File struct {
	Name, Type string
	Size       int64

	ctx   context.Context
	s     *Service
	id    int64
	key   string // names the object in the bucket, or is empty
	at    int64
	piece []byte
	held  int64 // the number of piece, or -1
}

// Open finds a file. The caller has checked that the reader may see it.
func (s *Service) Open(ctx context.Context, id int64) (*File, error) {
	f := &File{ctx: ctx, s: s, id: id, held: -1}
	err := s.DB.QueryRow(ctx, "SELECT name, mime_type, size, coalesce(storage_key, '') FROM files WHERE id = $1 AND created_at IS NOT NULL", id).
		Scan(&f.Name, &f.Type, &f.Size, &f.key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrMissing
	}
	return f, err
}

func (f *File) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += f.at
	case io.SeekEnd:
		offset += f.Size
	}
	if offset < 0 {
		return 0, errors.New("seek before the start of the file")
	}
	f.at = offset
	return offset, nil
}

func (f *File) Read(p []byte) (int, error) {
	if f.at >= f.Size {
		return 0, io.EOF
	}
	if number := f.at / pieceSize; number != f.held {
		if err := f.load(number); err != nil {
			return 0, err
		}
		f.held = number
	}
	start := f.at % pieceSize
	if start >= int64(len(f.piece)) {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, f.piece[start:])
	f.at += int64(n)
	return n, nil
}

func (f *File) load(number int64) error {
	if f.key == "" {
		err := f.s.DB.QueryRow(f.ctx, "SELECT data FROM file_pieces WHERE file_id = $1 AND number = $2", f.id, number).Scan(&f.piece)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// The file moved to the bucket meanwhile, or was deleted.
		err = f.s.DB.QueryRow(f.ctx, "SELECT coalesce(storage_key, '') FROM files WHERE id = $1", f.id).Scan(&f.key)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMissing
		}
		if err != nil {
			return err
		}
		if f.key == "" {
			return errors.New("the file is not in the database or in storage")
		}
	}
	if f.s.Store == nil {
		return errors.New("the file is in storage but no bucket is set up")
	}
	start := number * pieceSize
	end := min(start+pieceSize, f.Size) - 1
	body, err := f.s.Store.Read(f.ctx, f.key, fmt.Sprintf("bytes=%d-%d", start, end))
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, pieceSize))
	if err != nil {
		return err
	}
	if int64(len(data)) != end-start+1 {
		return io.ErrUnexpectedEOF
	}
	f.piece = data
	return nil
}

// images are the kinds that browsers may show.
var images = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// typeOf believes the content about being an image that browsers may show, and
// otherwise the sender.
func typeOf(start []byte, declared string) string {
	found, _, _ := strings.Cut(http.DetectContentType(start), ";")
	kind, _, err := mime.ParseMediaType(declared)
	if slices.Contains(images, found) || err != nil || !strings.Contains(kind, "/") || kind == "application/octet-stream" {
		return found
	}
	if slices.Contains(images, kind) || len(kind) > 100 || !utf8.ValidString(kind) {
		return "application/octet-stream"
	}
	return kind
}

// cleanName keeps the last part of a path, without characters that can't be seen
// and mislead. The result has at most 255 characters and keeps its extension.
func cleanName(name string) string {
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c) {
			return -1
		}
		return c
	}, strings.ToValidUTF8(name, "")))
	if name == "" {
		return "file"
	}
	if all := []rune(name); len(all) > 255 {
		end := []rune{}
		if dot := strings.LastIndex(name, "."); dot > 0 {
			if e := []rune(name[dot:]); len(e) <= 20 {
				end = e
			}
		}
		return string(all[:255-len(end)]) + string(end)
	}
	return name
}

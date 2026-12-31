package files

import (
	"context"
	"errors"
	"io"
	"math"
	"time"
)

// ValidPath says whether a file can have this address, after /user_uploads/.
func ValidPath(path string) bool { return path == normalizePath(path) && validPath(path) }

// Imported stores a file under the address that it had on another server. What an attempt
// that stopped has stored there goes away first, as it could be from a damaged copy.
func (s *Service) Imported(ctx context.Context, owner int64, name, path, declared string, created time.Time, src io.Reader) error {
	if !ValidPath(path) {
		return errors.New("a file can't have this address")
	}
	if _, err := s.DB.Exec(ctx, "DELETE FROM files WHERE path = $1", path); err != nil {
		return err
	}
	var id int64
	err := s.DB.QueryRow(ctx, "INSERT INTO files (uploaded_by, name, path) VALUES ($1, $2, $3) RETURNING id",
		owner, cleanName(name), path).Scan(&id)
	if err != nil {
		return err
	}
	size, kind, err := s.writePieces(ctx, id, declared, src, math.MaxInt64-1)
	if err == nil {
		err = s.addPreview(ctx, &arrived{id: id, size: size, kind: kind})
	}
	if err == nil {
		_, err = s.DB.Exec(ctx, "UPDATE files SET size = $2, mime_type = $3, created_at = $4 WHERE id = $1", id, size, kind, created)
	}
	return err
}

// NewPicture makes a picture of a person from an image.
func NewPicture(ctx context.Context, data []byte) (*PersonPicture, error) {
	small, medium, err := personPicture(ctx, data)
	return &PersonPicture{small, medium}, err
}

// EmojiPicture makes an emoji from an image. An animated one also has a still picture.
func EmojiPicture(ctx context.Context, data []byte) (picture, still []byte, err error) {
	return resizeEmoji(ctx, data)
}

// Adapted from Zulip: zerver/views/realm_emoji.py, zerver/actions/realm_emoji.py and
// zerver/lib/emoji.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0. Changed for Whisperwell: Go and PostgreSQL.

package files

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

const emojiPrefix = "/user_avatars/1/emoji/images/"

type emojiInfo struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Author int64   `json:"author_id"`
	URL    string  `json:"source_url"`
	Still  *string `json:"still_url"`
	Off    bool    `json:"deactivated"`
}

func emojiList(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, only int64) (map[string]emojiInfo, error) {
	rows, err := db.Query(ctx, `SELECT emoji_id::text, name, author_id, path, deactivated FROM realm_emoji
		WHERE $1::bigint = 0 OR emoji_id = $1`, only)
	if err != nil {
		return nil, err
	}
	all := map[string]emojiInfo{}
	var e emojiInfo
	var path string
	_, err = pgx.ForEachRow(rows, []any{&e.ID, &e.Name, &e.Author, &path, &e.Off}, func() error {
		e.URL = emojiPrefix + path
		e.Still = nil
		if strings.HasSuffix(path, ".gif") {
			still := e.URL + ".png"
			e.Still = &still
		}
		all[e.ID] = e
		return nil
	})
	return all, err
}

func (s *Service) listEmoji(c *zulipapi.Call) (any, error) {
	all, err := emojiList(c.Request.Context(), s.DB, 0)
	return map[string]any{"emoji": all}, err
}

func liveEmoji(live *events.Service) {
	live.State("realm_emoji", func(ctx context.Context, tx pgx.Tx, _ *zulipapi.Call, _ events.Wishes, state map[string]any) error {
		all, err := emojiList(ctx, tx, 0)
		state["realm_emoji"] = all
		return err
	})
	live.Kind("realm_emoji", func(ctx context.Context, tx pgx.Tx, to *events.Reader, c events.Change) ([]map[string]any, error) {
		id := strconv.FormatInt(c.Object, 10)
		if to.IndividualEmoji && c.Op == "update_one" {
			return []map[string]any{{"op": c.Op, "emoji_id": id, "data": map[string]bool{"deactivated": true}}}, nil
		}
		var only int64
		if to.IndividualEmoji {
			only = c.Object
		}
		all, err := emojiList(ctx, tx, only)
		if err != nil {
			return nil, err
		}
		if to.IndividualEmoji {
			e := all[id]
			e.Off = false
			return []map[string]any{{"op": "add", "emoji": e}}, nil
		}
		return []map[string]any{{"op": "update", "realm_emoji": all}}, nil
	})
}

var emojiName = regexp.MustCompile(`^[a-z0-9_-]+$`)

// Check before decoding, and again under the administration lock at the write.
func mayUploadEmoji(ctx context.Context, db access.Querier, u auth.User, name string) error {
	if u.Role == auth.Guest {
		return zulipapi.Fail("Not allowed for guest users")
	}
	may, err := access.May(ctx, db, u.ID, access.AddCustomEmoji)
	if err != nil {
		return err
	}
	if !may || u.BotType != 0 {
		return zulipapi.Fail("Insufficient permission")
	}
	if (markup.EmojiCode(name) != "" || name == "zulip") && !u.Administrator() {
		return zulipapi.Fail("Only administrators can override default emoji.")
	}
	return nil
}

func (s *Service) uploadEmoji(c *zulipapi.Call) (any, error) {
	name := strings.ReplaceAll(strings.TrimSpace(c.Path("emoji_name")), " ", "_")
	switch {
	case name == "":
		return nil, zulipapi.Fail("Emoji name is missing")
	case !emojiName.MatchString(name):
		return nil, zulipapi.Fail("Emoji names must contain only lowercase English letters, digits, spaces, dashes, and underscores.")
	case strings.HasSuffix(name, "-") || strings.HasSuffix(name, "_"):
		return nil, zulipapi.Fail("Emoji names must end with either a letter or digit.")
	case len(name) > 255:
		return nil, zulipapi.Fail("Emoji name is too long")
	}
	ctx := c.Request.Context()
	if err := mayUploadEmoji(ctx, s.DB, c.User, name); err != nil {
		return nil, err
	}
	var data []byte
	err := c.ReadFile(func(_, _ string, body io.Reader) error {
		const limit = 5 << 20
		var err error
		data, err = io.ReadAll(io.LimitReader(body, limit+1))
		if err != nil {
			return zulipapi.Fail("Invalid image format")
		}
		if len(data) > limit {
			return zulipapi.Fail("Uploaded file is larger than the allowed limit of 5 MiB")
		}
		return nil
	})
	if errors.Is(err, zulipapi.ErrNoFile) || errors.Is(err, zulipapi.ErrTwoFiles) {
		return nil, zulipapi.Fail("You must upload exactly one file.")
	}
	if err != nil {
		return nil, err
	}
	picture, still, err := resizeEmoji(ctx, data)
	if err != nil {
		return nil, err
	}
	ext := ".png"
	if still != nil {
		ext = ".gif"
	}
	return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if err := mayUploadEmoji(ctx, tx, u, name); err != nil {
			return err
		}
		var id int64
		err := tx.QueryRow(ctx, `INSERT INTO realm_emoji (name, author_id, path, picture, still)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT (name) WHERE NOT deactivated DO NOTHING RETURNING emoji_id`, name, u.ID, rand.Text()+ext, picture, still).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return zulipapi.Fail("A custom emoji with this name already exists.")
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT tell_everyone('realm_emoji','add',$1)", id)
		return err
	})
}

func missingEmoji(name string) error {
	return &zulipapi.Error{Status: 404, Code: "RESOURCE_NOT_FOUND", Message: "Emoji '" + name + "' does not exist"}
}

func (s *Service) deactivateEmoji(c *zulipapi.Call) (any, error) {
	ctx := c.Request.Context()
	name := c.Path("emoji_name")
	if !emojiName.MatchString(name) {
		return nil, missingEmoji(name)
	}
	return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		var id, author int64
		err := tx.QueryRow(ctx, "SELECT emoji_id, author_id FROM realm_emoji WHERE name = $1 AND NOT deactivated FOR UPDATE", name).Scan(&id, &author)
		if errors.Is(err, pgx.ErrNoRows) {
			return missingEmoji(name)
		}
		if err != nil {
			return err
		}
		if author != u.ID && !u.Administrator() {
			return zulipapi.Fail("Must be an organization administrator or emoji author")
		}
		if _, err := tx.Exec(ctx, "UPDATE realm_emoji SET deactivated = true WHERE emoji_id = $1", id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT tell_everyone('realm_emoji','update_one',$1)", id)
		return err
	})
}

func (s *Service) emojiPicture(w http.ResponseWriter, r *http.Request) {
	path := r.PathValue("name")
	if s.DB == nil || strings.ContainsRune(path, 0) {
		writeMissing(w, r)
		return
	}
	column := "picture"
	if strings.HasSuffix(path, ".gif.png") {
		path = strings.TrimSuffix(path, ".png")
		column = "still"
	}
	var data []byte
	err := s.DB.QueryRow(r.Context(), "SELECT "+column+" FROM realm_emoji WHERE path = $1", path).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		writeMissing(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Internal server error", 500)
		return
	}
	fileHeaders(w)
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	_, _ = w.Write(data)
}

// Adapted from Zulip: zerver/views/channel_folders.py,
// zerver/lib/channel_folders.py and zerver/actions/channel_folders.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. A folder can get other capitals, and
// can't come back with a name that another has now.

package channels

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/people"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

var errNoFolder = zulipapi.Fail("Invalid channel folder ID")

// folder is a folder in Zulip's format.
type folder struct {
	ID                  int64  `json:"id"`
	Name                string `json:"name"`
	Description         string `json:"description"`
	RenderedDescription string `json:"rendered_description"`
	Order               int64  `json:"order"`
	CreatorID           *int64 `json:"creator_id"`
	DateCreated         int64  `json:"date_created"`
	Archived            bool   `json:"is_archived"`
}

// folders lists all of them for everyone, as in Zulip: also those with only
// channels that someone doesn't know of.
func (s *Service) folders(c *zulipapi.Call) (any, error) {
	var in struct {
		Archived bool `json:"include_archived"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	all, err := foldersIn(c.Request.Context(), s.DB, in.Archived, nil)
	return map[string]any{"channel_folders": all}, err
}

// foldersIn reads all folders in their order, or only one.
func foldersIn(ctx context.Context, db querier, archived bool, only *int64) ([]folder, error) {
	rows, err := db.Query(ctx, `SELECT folder_id, name, description, place, creator_id, extract(epoch FROM created_at)::bigint, archived
		FROM channel_folders WHERE ($1 OR NOT archived) AND ($2::bigint IS NULL OR folder_id = $2) ORDER BY place, folder_id`, archived, only)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (f folder, err error) {
		err = row.Scan(&f.ID, &f.Name, &f.Description, &f.Order, &f.CreatorID, &f.DateCreated, &f.Archived)
		f.RenderedDescription = rendered(f.Description)
		return f, err
	})
}

// changeFolders runs a change that only administrators may make.
func (s *Service) changeFolders(c *zulipapi.Call, change func(ctx context.Context, tx pgx.Tx, u auth.User) error) error {
	ctx := c.Request.Context()
	return s.People.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
		if !u.Administrator() {
			return people.ErrAdminOnly
		}
		return change(ctx, tx, u)
	})
}

func checkFolderTexts(name, description *string) error {
	if name != nil && len([]rune(*name)) > MaxName {
		return zulipapi.Fail(fmt.Sprintf("name is too long (limit: %d characters)", MaxName))
	}
	if description != nil {
		if len([]rune(*description)) > MaxDescription {
			return zulipapi.Fail(fmt.Sprintf("description is too long (limit: %d characters)", MaxDescription))
		}
		if strings.ContainsRune(*description, 0) {
			return errDescription
		}
	}
	return nil
}

// checkFolderName checks a name for the folder id, or for a new one with 0.
func checkFolderName(ctx context.Context, tx pgx.Tx, id int64, name string) error {
	if strings.TrimSpace(name) == "" {
		return zulipapi.Fail("Channel folder name can't be empty.")
	}
	if at := people.InvalidCharacter(name); at > 0 {
		return zulipapi.Fail(fmt.Sprintf("Invalid character in channel folder name, at position %d.", at))
	}
	var taken bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM channel_folders WHERE lower(name) = lower($2) AND NOT archived AND folder_id <> $1)", id, name).Scan(&taken)
	if err == nil && taken {
		err = zulipapi.Fail("Channel folder name already in use")
	}
	return err
}

func (s *Service) createFolder(c *zulipapi.Call) (any, error) {
	if !c.User.Administrator() {
		return nil, people.ErrAdminOnly
	}
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if err := checkFolderTexts(&in.Name, &in.Description); err != nil {
		return nil, err
	}
	var id int64
	err := s.changeFolders(c, func(ctx context.Context, tx pgx.Tx, u auth.User) error {
		if err := checkFolderName(ctx, tx, 0, in.Name); err != nil {
			return err
		}
		// A new one is the last. Its number is what Zulip takes for that.
		return tx.QueryRow(ctx, `WITH new AS MATERIALIZED (SELECT nextval(pg_get_serial_sequence('channel_folders', 'folder_id')) AS id)
			INSERT INTO channel_folders (folder_id, name, description, creator_id, place) OVERRIDING SYSTEM VALUE
			SELECT id, $1, $2, $3, id FROM new RETURNING folder_id`, in.Name, in.Description, u.ID).Scan(&id)
	})
	return map[string]any{"channel_folder_id": id}, err
}

func (s *Service) updateFolder(c *zulipapi.Call) (any, error) {
	if !c.User.Administrator() {
		return nil, people.ErrAdminOnly
	}
	var in struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Archived    *bool   `json:"is_archived"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	if err := checkFolderTexts(in.Name, in.Description); err != nil {
		return nil, err
	}
	return nil, s.changeFolders(c, func(ctx context.Context, tx pgx.Tx, u auth.User) error {
		var was folder
		err := tx.QueryRow(ctx, "SELECT folder_id, name, description, archived FROM channel_folders WHERE folder_id = $1", c.ID("channel_folder_id")).
			Scan(&was.ID, &was.Name, &was.Description, &was.Archived)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoFolder
		}
		if err != nil {
			return err
		}
		is := was
		if in.Name != nil {
			is.Name = *in.Name
		}
		if in.Description != nil {
			is.Description = *in.Description
		}
		if in.Archived != nil {
			is.Archived = *in.Archived
		}
		if is.Name != was.Name || was.Archived && !is.Archived {
			if err := checkFolderName(ctx, tx, was.ID, is.Name); err != nil {
				return err
			}
		}
		if is.Archived && !was.Archived {
			var used bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM channels WHERE folder_id = $1)", was.ID).Scan(&used); err != nil {
				return err
			}
			if used {
				return zulipapi.Fail("You need to remove all the channels from this folder to archive it.")
			}
		}
		_, err = tx.Exec(ctx, "UPDATE channel_folders SET name = $2, description = $3, archived = $4 WHERE folder_id = $1", was.ID, is.Name, is.Description, is.Archived)
		return err
	})
}

// sortFolders takes the numbers of all folders in their new order, archived ones too.
func (s *Service) sortFolders(c *zulipapi.Call) (any, error) {
	if !c.User.Administrator() {
		return nil, people.ErrAdminOnly
	}
	var in struct {
		Order []int64 `json:"order"`
	}
	if err := c.Read(&in); err != nil {
		return nil, err
	}
	return nil, s.changeFolders(c, func(ctx context.Context, tx pgx.Tx, u auth.User) error {
		var missing bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM channel_folders WHERE folder_id <> ALL($1))", in.Order).Scan(&missing); err != nil {
			return err
		}
		if missing {
			return zulipapi.Fail("Invalid order mapping.")
		}
		// Of a number that is there twice, the last place counts.
		_, err := tx.Exec(ctx, `UPDATE channel_folders f SET place = o.place
			FROM (SELECT id, max(n) - 1 AS place FROM unnest($1::bigint[]) WITH ORDINALITY AS w(id, n) GROUP BY id) o
			WHERE f.folder_id = o.id AND f.place <> o.place`, in.Order)
		return err
	})
}

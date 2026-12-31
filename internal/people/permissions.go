// Adapted from Zulip: zerver/views/realm.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, as operations of our own that change
// one permission at a time.

package people

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

func settingOf(r access.Rule) setting {
	return setting{name: string(r.Permission), everyone: r.Everyone, somebody: r.Somebody}
}

func permissionSettings() (all []setting) {
	for _, r := range access.Rules {
		all = append(all, settingOf(r))
	}
	return all
}

// permission is one as the page gets it.
type permission struct {
	Name     access.Permission `json:"name"`
	Value    value             `json:"value"`
	Owners   bool              `json:"owners"`
	Everyone bool              `json:"everyone"`
	Nobody   bool              `json:"nobody"`
}

func (s *Service) permissions(w http.ResponseWriter, r *http.Request, u auth.User) error {
	if !u.Administrator() {
		return httpapi.Fail(http.StatusForbidden, "Only an administrator can see this.")
	}
	all := []permission{}
	var disabled bool
	batch := &pgx.Batch{}
	batch.Queue("SELECT disabled FROM presence_settings").QueryRow(func(row pgx.Row) error { return row.Scan(&disabled) })
	for _, rule := range access.Rules {
		batch.Queue("SELECT " + valueSQL("p."+string(rule.Permission)) + " FROM permissions p").QueryRow(func(row pgx.Row) error {
			p := permission{Name: rule.Permission, Owners: rule.Owners, Everyone: rule.Everyone, Nobody: !rule.Somebody}
			var data []byte
			if err := row.Scan(&data); err != nil {
				return err
			}
			if err := json.Unmarshal(data, &p.Value); err != nil {
				return err
			}
			all = append(all, p)
			return nil
		})
	}
	if err := s.DB.SendBatch(r.Context(), batch).Close(); err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"permissions": all, "presenceDisabled": disabled})
	return nil
}

func (s *Service) changePermission(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[Change](w, r)
	if err != nil {
		return err
	}
	if in.New == nil || in.Old == nil {
		return httpapi.Fail(http.StatusBadRequest, "Send the new value and the old one.")
	}
	for _, rule := range access.Rules {
		if string(rule.Permission) != r.PathValue("name") {
			continue
		}
		ctx := r.Context()
		err := s.Auth.Administer(ctx, u, func(tx pgx.Tx, u auth.User) error {
			if rule.Owners && u.Role != auth.Owner {
				return httpapi.Fail(http.StatusForbidden, "Only an owner can change this.")
			}
			_, err := ChangeSetting(ctx, tx, "permissions", "id", 1, settingOf(rule), &in)
			return err
		})
		var refused *zulipapi.Error
		if errors.As(err, &refused) {
			status := http.StatusBadRequest
			if refused.Code == "EXPECTATION_MISMATCH" {
				status = http.StatusConflict
			}
			return httpapi.Fail(status, refused.Message)
		}
		if err == nil {
			w.WriteHeader(http.StatusNoContent)
		}
		return err
	}
	return httpapi.Fail(http.StatusNotFound, "The permission was not found.")
}

// Package people manages groups, and says who is in which one.
package people

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/api"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/httpapi"
)

const maxGroupName = 255

// Service answers the operations for groups.
type Service struct {
	DB   *pgxpool.Pool
	Auth *auth.Service
}

// Routes adds the operations. All of them are for administrators.
func (s *Service) Routes(mux *http.ServeMux) {
	const group = "/whisperwell/1/group"
	mux.HandleFunc("GET "+group, s.Auth.Require(administrators(s.list)))
	mux.HandleFunc("POST "+group, s.Auth.Require(administrators(s.create)))
	mux.HandleFunc("PUT "+group+"/{groupId}", s.Auth.Require(administrators(s.rename)))
	mux.HandleFunc("DELETE "+group+"/{groupId}", s.Auth.Require(administrators(s.remove)))
	mux.HandleFunc("GET "+group+"/{groupId}/member", s.Auth.Require(administrators(s.members)))
	mux.HandleFunc("PUT "+group+"/{groupId}/member/{userId}", s.Auth.Require(administrators(s.add)))
	mux.HandleFunc("DELETE "+group+"/{groupId}/member/{userId}", s.Auth.Require(administrators(s.removeMember)))
}

var (
	missingGroup  = httpapi.Fail(http.StatusNotFound, "The group was not found.")
	missingPerson = httpapi.Fail(http.StatusNotFound, "The person was not found.")
)

func administrators(h func(http.ResponseWriter, *http.Request, auth.User) error) func(http.ResponseWriter, *http.Request, auth.User) error {
	return func(w http.ResponseWriter, r *http.Request, u auth.User) error {
		if !u.Administrator() {
			return httpapi.Fail(http.StatusForbidden, "Only an administrator can manage groups.")
		}
		return h(w, r, u)
	}
}

func groupName(w http.ResponseWriter, r *http.Request) (string, error) {
	in, err := httpapi.Read[api.GroupChange](w, r)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxGroupName || strings.ContainsRune(name, 0) {
		return "", httpapi.Invalid(map[string]string{"name": "Use a name of 1 to 255 characters."})
	}
	return name, nil
}

// nameTaken explains a failure to save a name that another group has.
func nameTaken(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "groups_name" {
		return httpapi.Invalid(map[string]string{"name": "Another group has this name."})
	}
	return err
}

func (s *Service) list(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	rows, err := s.DB.Query(r.Context(), `SELECT g.group_id, g.name, g.built_in IS NOT NULL,
			EXISTS (SELECT FROM provider_groups p WHERE p.group_id = g.group_id),
			(SELECT count(*) FROM group_people p WHERE p.group_id = g.group_id)
		FROM groups g ORDER BY lower(g.name)`)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (g api.ManagedGroup, err error) {
		return g, row.Scan(&g.GroupId, &g.Name, &g.BuiltIn, &g.Managed, &g.Members)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request, u auth.User) error {
	name, err := groupName(w, r)
	if err != nil {
		return err
	}
	g := api.ManagedGroup{Name: name}
	if err := s.Auth.Administer(r.Context(), u, func(tx pgx.Tx, _ auth.User) error {
		return tx.QueryRow(r.Context(), "INSERT INTO groups (name) VALUES ($1) RETURNING group_id", name).Scan(&g.GroupId)
	}); err != nil {
		return nameTaken(err)
	}
	httpapi.JSON(w, http.StatusCreated, g)
	return nil
}

// change runs a change to a group that isn't built in, and locks it: a change
// that depends on who is in the group waits for that. It answers 204.
func (s *Service) change(w http.ResponseWriter, r *http.Request, u auth.User, do func(tx pgx.Tx, id int64, managed bool) error) error {
	ctx, id := r.Context(), httpapi.ID(r, "groupId")
	err := s.Auth.Administer(ctx, u, func(tx pgx.Tx, _ auth.User) error {
		var builtIn, managed bool
		err := tx.QueryRow(ctx, "SELECT built_in IS NOT NULL FROM groups WHERE group_id = $1 FOR UPDATE", id).Scan(&builtIn)
		if errors.Is(err, pgx.ErrNoRows) {
			return missingGroup
		}
		if err != nil {
			return err
		}
		if builtIn {
			return httpapi.Fail(http.StatusBadRequest, "This group is built in and cannot be changed.")
		}
		// Ask only now that the group is locked: it may just have been mapped.
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM provider_groups WHERE group_id = $1)", id).Scan(&managed); err != nil {
			return err
		}
		return do(tx, id, managed)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) rename(w http.ResponseWriter, r *http.Request, u auth.User) error {
	name, err := groupName(w, r)
	if err != nil {
		return err
	}
	return s.change(w, r, u, func(tx pgx.Tx, id int64, _ bool) error {
		_, err := tx.Exec(r.Context(), "UPDATE groups SET name = $2 WHERE group_id = $1", id, name)
		return nameTaken(err)
	})
}

func (s *Service) remove(w http.ResponseWriter, r *http.Request, u auth.User) error {
	return s.change(w, r, u, func(tx pgx.Tx, id int64, _ bool) error {
		_, err := tx.Exec(r.Context(), "DELETE FROM groups WHERE group_id = $1", id)
		return err
	})
}

// members lists who is in a group. In one that isn't built in, that includes
// people whose accounts are turned off, so that they can be removed.
func (s *Service) members(w http.ResponseWriter, r *http.Request, u auth.User) error {
	id := httpapi.ID(r, "groupId")
	var there bool
	if err := s.DB.QueryRow(r.Context(), "SELECT EXISTS (SELECT FROM groups WHERE group_id = $1)", id).Scan(&there); err != nil {
		return err
	}
	if !there {
		return missingGroup
	}
	return s.Auth.PeoplePage(w, r, u, `u.user_id IN (SELECT user_id FROM group_people WHERE group_id = $1
		UNION SELECT user_id FROM group_members WHERE group_id = $1)`, id)
}

func (s *Service) changeMembers(w http.ResponseWriter, r *http.Request, u auth.User, sql string) error {
	return s.change(w, r, u, func(tx pgx.Tx, id int64, managed bool) error {
		if managed {
			return httpapi.Fail(http.StatusBadRequest, "The identity provider manages this group. Change who is in it there.")
		}
		done, err := tx.Exec(r.Context(), sql, id, httpapi.ID(r, "userId"))
		if err == nil && done.RowsAffected() == 0 {
			return missingPerson
		}
		return err
	})
}

func (s *Service) add(w http.ResponseWriter, r *http.Request, u auth.User) error {
	return s.changeMembers(w, r, u, `INSERT INTO group_members (group_id, user_id)
		SELECT $1::bigint, user_id FROM users WHERE user_id = $2
		ON CONFLICT (group_id, user_id) DO UPDATE SET user_id = excluded.user_id`)
}

func (s *Service) removeMember(w http.ResponseWriter, r *http.Request, u auth.User) error {
	return s.changeMembers(w, r, u, "DELETE FROM group_members WHERE group_id = $1 AND user_id = $2")
}

// Package imports fills an empty server with what an export from Zulip has.
//
// The meaning of the tables and flags is adapted from Zulip: zerver/lib/export.py,
// zerver/lib/import_realm.py, zerver/lib/soft_deactivation.py and zerver/models, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: Go, our tables, and what someone may read as times.
package imports

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

// export is the folder that Zulip's export command writes. Nothing outside of it is opened.
type export struct {
	root *os.Root
	// counts are Zulip's own: how many rows each table has in each file.
	counts   map[string]map[string]int64
	messages []string // the files with messages, in their order
}

var (
	known   = regexp.MustCompile(`^13\.\d+(\.\d+)?$`)
	version = regexp.MustCompile(`^\d+(\.\d+){1,2}`)
	number  = regexp.MustCompile(`^\d{1,19}$`)
)

func open(folder string) (*export, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, fmt.Errorf("open the export: %w. If it's a .tar.gz file, unpack it first", err)
	}
	x := &export{root: root, counts: map[string]map[string]int64{}}
	var status struct {
		Version string `json:"zulip_version"`
	}
	if err := x.whole("migration_status.json", &status); err != nil {
		return x, fmt.Errorf("this doesn't look like an export from Zulip: %w", err)
	}
	if !known.MatchString(status.Version) {
		return x, fmt.Errorf("the export is from Zulip %q, and only 13 is supported. Upgrade that server to Zulip 13, and export again", version.FindString(status.Version))
	}
	var stats map[string]json.RawMessage
	if err := x.whole("stats.json", &stats); err != nil {
		return x, err
	}
	for name, raw := range stats {
		var tables map[string]int64
		if json.Unmarshal(raw, &tables) == nil { // others are one number
			x.counts[name] = tables
		}
	}
	for n := 1; ; n++ {
		name := fmt.Sprintf("messages-%06d", n)
		if _, ok := x.counts[name]; !ok {
			break
		}
		x.messages = append(x.messages, name)
	}
	listed := 0
	for name := range x.counts {
		if strings.HasPrefix(name, "messages-") {
			listed++
		}
	}
	there, err := fs.Glob(root.FS(), "messages-*.json")
	if err != nil {
		return x, err
	}
	if listed != len(x.messages) || len(there) != len(x.messages) {
		return x, fmt.Errorf("the export isn't complete: stats.json lists %d files with messages, %d of them without a gap, and the folder has %d", listed, len(x.messages), len(there))
	}
	return x, nil
}

func (x *export) close() { _ = x.root.Close() }

// whole reads a small file.
func (x *export) whole(name string, into any) error {
	f, err := x.root.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := json.NewDecoder(bufio.NewReader(f)).Decode(into); err != nil {
		return fmt.Errorf("%s isn't what Zulip writes: %w", name, plain(err))
	}
	return nil
}

// plain leaves out what an error of the JSON package says about the data.
func plain(err error) error {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return fmt.Errorf("broken after %d bytes", syntax.Offset)
	}
	var kind *json.UnmarshalTypeError
	if errors.As(err, &kind) {
		return fmt.Errorf("%s can't be %s", kind.Field, strings.Fields(kind.Value)[0])
	}
	return err
}

// each calls the function of a table for each of its rows, and skips other tables. The
// tables come in the order of the file. Then it checks that no row is missing.
func (x *export) each(file string, tables map[string]func(row) error) error {
	f, err := x.root.Open(file + ".json")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	d := json.NewDecoder(bufio.NewReaderSize(f, 1<<20))
	broken := func(err error) error { return fmt.Errorf("%s.json isn't what Zulip writes: %w", file, plain(err)) }
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return broken(errors.Join(err, errors.New("it has no tables")))
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return broken(err)
		}
		table, _ := t.(string)
		use := tables[table]
		t, err = d.Token()
		if err != nil {
			return broken(err)
		}
		if t == json.Delim('{') {
			return broken(fmt.Errorf("%s has no rows", table))
		}
		if t != json.Delim('[') {
			continue // one value, such as where the export comes from
		}
		var n int64
		for ; d.More(); n++ {
			if use == nil {
				var skipped json.RawMessage
				if err := d.Decode(&skipped); err != nil {
					return broken(err)
				}
				continue
			}
			r := row{table: file + ".json: " + table, problem: new(error)}
			if err := d.Decode(&r.fields); err != nil {
				return broken(err)
			}
			err := use(r)
			if *r.problem != nil {
				err = *r.problem
			}
			if err != nil {
				return err
			}
		}
		if _, err := d.Token(); err != nil {
			return broken(err)
		}
		if want, ok := x.counts[file][table]; ok && want != n {
			return fmt.Errorf("%s.json: %s has %d rows, and stats.json says %d. The export isn't complete", file, table, n, want)
		}
		seen[table] = true
	}
	for table := range tables {
		if !seen[table] {
			return fmt.Errorf("%s.json: there is no %s", file, table)
		}
	}
	return nil
}

// row is one of a table. The first problem with a field is kept, so that a caller can read
// several fields and look once. It names the table, the row and the field, but no data.
type row struct {
	table   string
	fields  map[string]json.RawMessage
	problem *error
}

func (r row) fail(name, what string) {
	if *r.problem == nil {
		id := string(r.fields["id"])
		if !number.MatchString(id) {
			id = "?" // it could be anything in an export that isn't Zulip's
		}
		*r.problem = fmt.Errorf("%s: %s of number %s %s", r.table, name, id, what)
	}
}

func (r row) null(name string) bool { return string(r.fields[name]) == "null" }

func read[T any](r row, name string) (value T) {
	raw, ok := r.fields[name]
	switch {
	case !ok:
		r.fail(name, "is missing")
	case string(raw) == "null":
		r.fail(name, "is empty")
	default:
		if json.Unmarshal(raw, &value) != nil {
			r.fail(name, "has the wrong type")
		}
	}
	return value
}

// maybe is read for a field that can be empty.
func maybe[T any](r row, name string) *T {
	if r.null(name) {
		return nil
	}
	value := read[T](r, name)
	return &value
}

func (r row) id(name string) int64    { return read[int64](r, name) }
func (r row) text(name string) string { return read[string](r, name) }
func (r row) yes(name string) bool    { return read[bool](r, name) }
func (r row) time(name string) time.Time {
	return moment(read[float64](r, name))
}

func moment(seconds float64) time.Time {
	return time.UnixMicro(int64(math.Round(seconds * 1e6))).UTC()
}

// file opens one of the uploaded files. Without one, the error is fs.ErrNotExist.
func (x *export) file(folder, name string) (io.ReadCloser, error) {
	return x.root.Open(path.Join(folder, name))
}

// chosen returns the settings that people chose themselves, by their ID. Only exports from
// Whisperwell say that. For others it's nil.
func (x *export) chosen() (map[string][]string, error) {
	f, err := x.root.Open("whisperwell.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	ours := struct {
		Edited map[string][]string `json:"edited_settings"`
	}{map[string][]string{}}
	if err := json.NewDecoder(f).Decode(&ours); err != nil {
		return nil, fmt.Errorf("read whisperwell.json: %w", err)
	}
	return ours.Edited, nil
}

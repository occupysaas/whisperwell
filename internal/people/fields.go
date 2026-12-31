// Adapted from Zulip: zerver/views/custom_profile_fields.py,
// zerver/actions/custom_profile_fields.py, zerver/models/custom_profile_fields.py and
// zerver/lib/validator.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go with PostgreSQL transactions. Links are
// only HTTP and HTTPS. A guest sees what people say about themselves only if they share
// something with them.

package people

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/events"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/notices"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// The kinds of fields, with their numbers in the API.
const (
	shortText = iota + 1
	paragraph
	dropdown
	date
	link
	persons
	elsewhere // an account on another site
	pronouns
)

var fieldKinds = map[string]map[string]any{
	"SHORT_TEXT":       {"id": shortText, "name": "Short text"},
	"PARAGRAPH":        {"id": paragraph, "name": "Paragraph"},
	"DROPDOWN":         {"id": dropdown, "name": "Dropdown"},
	"DATE":             {"id": date, "name": "Date"},
	"URL":              {"id": link, "name": "Link"},
	"USER":             {"id": persons, "name": "Users"},
	"EXTERNAL_ACCOUNT": {"id": elsewhere, "name": "External account"},
	"PRONOUNS":         {"id": pronouns, "name": "Pronouns"},
}

const (
	mostInSummary = 2
	mostPersons   = 100 // in one value
	longestLink   = 2048
	largestData   = 20_000         // bytes that describe one field
	longestChoice = 50             // what is saved for a choice
	mostAnswers   = 100            // in one request
	username      = "%(username)s" // stands for the account in an address
)

// field is one that administrators set up, in Zulip's format.
type field struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Kind     int    `json:"type"`
	Hint     string `json:"hint"`
	Data     string `json:"field_data"`
	Position int64  `json:"order"`
	Required bool   `json:"required"`
	Editable bool   `json:"editable_by_user"`
	Summary  bool   `json:"display_in_profile_summary,omitempty"`
	Matching bool   `json:"use_for_user_matching,omitempty"`
}

func fields(ctx context.Context, db querier) ([]field, error) {
	rows, err := db.Query(ctx, "SELECT id, name, kind, hint, data, position, required, editable, summary, matching FROM profile_fields ORDER BY position, id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[field])
}

func fieldsLive(live *events.Service) {
	const kind = "custom_profile_fields"
	live.State(kind, func(ctx context.Context, tx pgx.Tx, _ *zulipapi.Call, _ events.Wishes, state map[string]any) error {
		all, err := fields(ctx, tx)
		state[kind], state["custom_profile_field_types"] = all, fieldKinds
		return err
	})
	live.Kind(kind, func(_ context.Context, _ pgx.Tx, _ *events.Reader, c events.Change) ([]map[string]any, error) {
		return []map[string]any{{"fields": json.RawMessage(c.Note)}}, nil
	})
}

func (s *Service) fieldRoutes(a *zulipapi.API) {
	a.Handle("get-custom-profile-fields", func(c *zulipapi.Call) (any, error) {
		all, err := fields(c.Request.Context(), s.DB)
		return map[string]any{"custom_fields": all}, err
	})
	for op, change := range map[string]func(context.Context, pgx.Tx, *zulipapi.Call, []field, map[string]any) error{
		"create-custom-profile-field": createField, "update-custom-profile-field": updateField,
		"delete-custom-profile-field": deleteField, "reorder-custom-profile-fields": reorderFields,
	} {
		a.Handle(op, func(c *zulipapi.Call) (any, error) {
			ctx := c.Request.Context()
			result := map[string]any{}
			// Change locks administration before the fields are read.
			err := s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error {
				if !u.Administrator() {
					return errAdminOnly
				}
				all, err := fields(ctx, tx)
				if err != nil {
					return err
				}
				if err := change(ctx, tx, c, all, result); err != nil {
					return err
				}
				// A queue may read several changes together. Keep each as it was.
				if all, err = fields(ctx, tx); err != nil {
					return err
				}
				note, err := plainJSON(all)
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, "SELECT tell_everyone('custom_profile_fields', NULL, NULL, NULL, $1)", note)
				return err
			})
			return result, err
		})
	}
	own := func(change func(context.Context, pgx.Tx, auth.User, *zulipapi.Call) error) zulipapi.Handler {
		return func(c *zulipapi.Call) (any, error) {
			if c.User.BotType != 0 {
				return nil, zulipapi.Fail("This endpoint does not accept bot requests.")
			}
			ctx := c.Request.Context()
			return nil, s.Auth.Change(ctx, c.User, func(tx pgx.Tx, u auth.User) error { return change(ctx, tx, u, c) })
		}
	}
	a.Handle("update-profile-data", own(func(ctx context.Context, tx pgx.Tx, u auth.User, c *zulipapi.Call) error {
		var in struct {
			Data []answer `json:"data"`
		}
		if err := c.Read(&in); err != nil {
			return err
		}
		return setProfile(ctx, tx, u, u, in.Data)
	}))
	a.Handle("remove-profile-data", own(func(ctx context.Context, tx pgx.Tx, u auth.User, c *zulipapi.Call) error {
		var in struct {
			Data []int64 `json:"data"`
		}
		if err := c.Read(&in); err != nil {
			return err
		}
		if len(in.Data) > mostAnswers {
			return errManyAnswers
		}
		all, err := fields(ctx, tx)
		for _, id := range in.Data {
			if err == nil {
				_, err = clearAnswer(ctx, tx, u, u, all, id)
			}
		}
		return err
	}))
}

// wish is what a request says about a field. What it leaves out stays.
type wish struct {
	Kind     int             `json:"field_type"`
	Name     *string         `json:"name"`
	Hint     *string         `json:"hint"`
	Data     json.RawMessage `json:"field_data"`
	Summary  *bool           `json:"display_in_profile_summary"`
	Required *bool           `json:"required"`
	Editable *bool           `json:"editable_by_user"`
	Matching *bool           `json:"use_for_user_matching"`
}

func (w wish) into(f *field) {
	for to, from := range map[*bool]*bool{&f.Summary: w.Summary, &f.Required: w.Required, &f.Editable: w.Editable, &f.Matching: w.Matching} {
		if from != nil {
			*to = *from
		}
	}
	if w.Name != nil {
		f.Name = savable(strings.TrimSpace(*w.Name))
	}
	if w.Hint != nil {
		f.Hint = savable(*w.Hint)
	}
}

func createField(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, all []field, result map[string]any) error {
	var w wish
	if err := c.Read(&w); err != nil {
		return err
	}
	f := field{Kind: w.Kind, Editable: true}
	w.into(&f)
	data, err := readData(w.Data)
	if err == nil {
		err = f.check(all, data)
	}
	if err != nil {
		return err
	}
	if f.Kind == dropdown || f.Kind == elsewhere {
		f.Data = data.String()
	}
	if known, ok := Accounts[data.site()]; ok && f.Kind == elsewhere {
		f.Name, f.Hint, f.Data = known.Name, known.Hint, entries{{key: "subtype", text: data.site()}}.String()
	}
	err = tx.QueryRow(ctx, `INSERT INTO profile_fields (name, kind, hint, data, position, required, editable, summary, matching)
		VALUES ($1, $2, $3, $4, 0, $5, $6, $7, $8) RETURNING id`, f.Name, f.Kind, f.Hint, f.Data, f.Required, f.Editable, f.Summary, f.Matching).Scan(&f.ID)
	if err != nil {
		return nameTaken(err)
	}
	result["id"] = f.ID
	_, err = tx.Exec(ctx, "UPDATE profile_fields SET position = id WHERE id = $1", f.ID)
	return err
}

func updateField(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, all []field, _ map[string]any) error {
	old, err := chosen(all, c.ID("field_id"))
	if err != nil {
		return err
	}
	var w wish
	if err := c.Read(&w); err != nil {
		return err
	}
	f := old
	w.into(&f)
	before, err := readData(json.RawMessage(old.Data))
	if err != nil {
		return err
	}
	data := before
	if w.Data != nil {
		if data, err = readData(w.Data); err != nil {
			return err
		}
	}
	if f.Summary && !old.Summary && full(all, f.ID) {
		return errSummaryFull
	}
	if _, known := Accounts[before.site()]; known && f.Kind == elsewhere && (f.Name != old.Name || f.Hint != old.Hint || !data.same(before)) {
		return zulipapi.Fail("Default custom field cannot be updated.")
	}
	if err := f.check(all, data); err != nil {
		return err
	}
	if w.Data != nil && (f.Kind == dropdown || f.Kind == elsewhere) {
		f.Data = data.String()
	}
	if f.Kind == dropdown {
		// Whoever chose something that is no choice any more has no answer now.
		kept := []string{}
		for _, e := range data {
			kept = append(kept, e.key)
		}
		rows, err := tx.Query(ctx, "DELETE FROM profile_values WHERE field_id = $1 AND value <> ALL($2) RETURNING user_id", f.ID, kept)
		if err != nil {
			return err
		}
		people, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		slices.Sort(people)
		for _, person := range people {
			if err := tellAnswer(ctx, tx, person, f.ID, nil, nil); err != nil {
				return err
			}
		}
	}
	_, err = tx.Exec(ctx, "UPDATE profile_fields SET name = $2, hint = $3, data = $4, required = $5, editable = $6, summary = $7, matching = $8 WHERE id = $1",
		f.ID, f.Name, f.Hint, f.Data, f.Required, f.Editable, f.Summary, f.Matching)
	return nameTaken(err)
}

func deleteField(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, all []field, _ map[string]any) error {
	f, err := chosen(all, c.ID("field_id"))
	if err == nil {
		_, err = tx.Exec(ctx, "DELETE FROM profile_fields WHERE id = $1", f.ID)
	}
	return err
}

func reorderFields(ctx context.Context, tx pgx.Tx, c *zulipapi.Call, all []field, _ map[string]any) error {
	var in struct {
		Order []int64 `json:"order"`
	}
	if err := c.Read(&in); err != nil {
		return err
	}
	places := map[int64]int{}
	for i, id := range in.Order {
		places[id] = i
	}
	for _, f := range all {
		place, ok := places[f.ID]
		if !ok {
			return zulipapi.Fail("Invalid order mapping.")
		}
		if _, err := tx.Exec(ctx, "UPDATE profile_fields SET position = $2 WHERE id = $1", f.ID, place); err != nil {
			return err
		}
	}
	return nil
}

var errSummaryFull = zulipapi.Fail("Only 2 custom profile fields can be displayed in the profile summary.")

func full(all []field, but int64) bool {
	n := 0
	for _, f := range all {
		if f.Summary && f.ID != but {
			n++
		}
	}
	return n >= mostInSummary
}

func chosen(all []field, id int64) (field, error) {
	for _, f := range all {
		if f.ID == id {
			return f, nil
		}
	}
	return field{}, zulipapi.Fail(fmt.Sprintf("Field id %d not found.", id))
}

func nameTaken(err error) error {
	var known *pgconn.PgError
	if errors.As(err, &known) && known.Code == "23505" {
		return zulipapi.Fail("A field with that label already exists.")
	}
	return err
}

// check says what is wrong with a field and its data, in Zulip's order.
func (f field) check(all []field, data entries) error {
	if f.Summary && full(all, f.ID) {
		return errSummaryFull
	}
	switch f.Kind {
	case dropdown:
		if len(data) == 0 {
			return zulipapi.Fail("Field must have at least one choice.")
		}
		if err := data.checkChoices(); err != nil {
			return err
		}
	case elsewhere:
		if err := data.checkAccount(); err != nil {
			return err
		}
	}
	if _, known := Accounts[data.site()]; !known || f.Kind != elsewhere {
		if f.Name == "" {
			return zulipapi.Fail("Label cannot be blank.")
		}
		if err := tooLong("hint", f.Hint, 80); err != nil {
			return err
		}
		if err := tooLong("name", f.Name, 40); err != nil {
			return err
		}
	}
	if f.Kind < shortText || f.Kind > pronouns {
		return zulipapi.Fail("Invalid field type.")
	}
	if f.Summary && f.Kind == persons {
		return zulipapi.Fail("Field type not supported for display in profile summary.")
	}
	if f.Matching && f.Kind != shortText && f.Kind != elsewhere {
		return zulipapi.Fail("Field type not supported for use for user matching.")
	}
	return nil
}

func tooLong(name, text string, most int) error {
	if utf8.RuneCountInString(text) > most {
		return zulipapi.Fail(fmt.Sprintf("%s is too long (limit: %d characters)", name, most))
	}
	return nil
}

// entries are the data of a field, in the order in which they were written: choices, or
// what is known about an account.
type entries []entry
type entry struct {
	key  string
	text string  // or
	more entries // for a choice
	deep bool
}

// readData reads an object with text, or with objects that have text.
func readData(raw json.RawMessage) (entries, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if len(raw) > largestData {
		return nil, zulipapi.Fail(fmt.Sprintf("field_data is too long (limit: %d bytes)", largestData))
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	return readEntries(d, "field_data", false)
}

func readEntries(d *json.Decoder, at string, inside bool) (entries, error) {
	wrong := zulipapi.Fail("Invalid field_data")
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, wrong
	}
	found := entries{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, wrong
		}
		e := entry{key: savable(t.(string))}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, wrong
		}
		switch {
		case value[0] == '"':
			if err := json.Unmarshal(value, &e.text); err != nil {
				return nil, wrong
			}
			e.text = savable(e.text)
		case value[0] == '{' && !inside:
			e.deep = true
			if e.more, err = readEntries(json.NewDecoder(bytes.NewReader(value)), at+"["+strconv.Quote(e.key)+"]", true); err != nil {
				return nil, err
			}
		default:
			return nil, wrong
		}
		// The last of the same name counts, in the place of the first.
		if i := slices.IndexFunc(found, func(o entry) bool { return o.key == e.key }); i >= 0 {
			found[i] = e
		} else {
			found = append(found, e)
		}
	}
	return found, nil
}

func (all entries) find(key string) (entry, bool) {
	i := slices.IndexFunc(all, func(e entry) bool { return e.key == key })
	if i < 0 {
		return entry{}, false
	}
	return all[i], true
}

func (all entries) site() string {
	e, _ := all.find("subtype")
	return e.text
}

func (all entries) same(other entries) bool {
	if len(all) != len(other) {
		return false
	}
	for _, e := range all {
		o, ok := other.find(e.key)
		if !ok || o.text != e.text || o.deep != e.deep || !e.more.same(o.more) {
			return false
		}
	}
	return true
}

func (all entries) String() string {
	var out strings.Builder
	out.WriteByte('{')
	for i, e := range all {
		if i > 0 {
			out.WriteByte(',')
		}
		key, _ := plainJSON(e.key)
		value, _ := plainJSON(e.text)
		if e.deep {
			value = e.more.String()
		}
		out.WriteString(key + ":" + value)
	}
	out.WriteByte('}')
	return out.String()
}

// plainJSON leaves <, > and & as they are.
func plainJSON(value any) (string, error) {
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	err := e.Encode(value)
	return strings.TrimSpace(out.String()), err
}

// only checks the names of what is in an object: all of needed, and perhaps some others.
func (all entries) only(at string, needed []string, others ...string) error {
	for _, name := range needed {
		e, ok := all.find(name)
		place := fmt.Sprintf("%s[\"%s\"]", at, name)
		switch {
		case !ok:
			return zulipapi.Fail(name + " key is missing from " + at)
		case e.deep:
			return zulipapi.Fail(place + " is not a string")
		case strings.TrimSpace(e.text) == "":
			return zulipapi.Fail(place + " cannot be blank.")
		}
	}
	unknown := []string{}
	for _, e := range all {
		if !slices.Contains(needed, e.key) && !slices.Contains(others, e.key) {
			unknown = append(unknown, e.key)
		}
	}
	if len(unknown) > 0 {
		return zulipapi.Fail("Unexpected arguments: " + strings.Join(unknown, ", "))
	}
	return nil
}

func (all entries) checkChoices() error {
	texts := map[string]bool{}
	for _, e := range all {
		if strings.TrimSpace(e.key) == "" {
			return zulipapi.Fail("'value' cannot be blank.")
		}
		if err := tooLong("value", e.key, longestChoice); err != nil {
			return err
		}
		if !e.deep {
			return zulipapi.Fail("field_data is not a dict")
		}
		if err := e.more.only("field_data", []string{"text", "order"}); err != nil {
			return err
		}
		text, _ := e.more.find("text")
		texts[text.text] = true
	}
	if len(texts) != len(all) {
		return zulipapi.Fail("Field must not have duplicate choices.")
	}
	return nil
}

func (all entries) checkAccount() error {
	pattern, ok := all.find("url_pattern")
	const place = `field_data["url_pattern"]`
	// Zulip looks at what is needed, then at the address, then at the rest.
	if err := all.only("field_data", []string{"subtype"}, keysOf(all)...); err != nil {
		return err
	}
	switch {
	case ok && pattern.deep:
		return zulipapi.Fail(place + " is not a string")
	case ok && pattern.text != "" && strings.Count(pattern.text, username) != 1:
		return zulipapi.Fail("URL pattern must contain '" + username + "'.")
	case ok && pattern.text != "" && !validLink(strings.Replace(pattern.text, username, "username", 1)):
		return zulipapi.Fail(place + " is not a URL")
	}
	if err := all.only("field_data", []string{"subtype"}, "url_pattern"); err != nil {
		return err
	}
	if _, known := Accounts[all.site()]; !known && all.site() != "custom" {
		return zulipapi.Fail("Invalid external account type")
	}
	return nil
}

func keysOf(all entries) []string {
	keys := []string{}
	for _, e := range all {
		keys = append(keys, e.key)
	}
	return keys
}

var hostName = regexp.MustCompile(`^(?i:localhost|([\p{L}\p{N}]([\p{L}\p{N}-]*[\p{L}\p{N}])?\.)+[\p{L}\p{N}]([\p{L}\p{N}-]*[\p{L}\p{N}]))\.?$`)

// validLink accepts an address of a website, with its scheme.
func validLink(text string) bool {
	if len(text) > longestLink || strings.ContainsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil {
		return false // a name before the @ can look like another site
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n > 65535 {
			return false
		}
	}
	host := u.Hostname()
	return net.ParseIP(host) != nil || len(host) <= 253 && hostName.MatchString(host)
}

// answer is what someone says in a field.
type answer struct {
	ID    int64           `json:"id"`
	Value json.RawMessage `json:"value"`
}

// text checks an answer, and returns it as it's saved.
func (f field) text(ctx context.Context, tx pgx.Tx, raw json.RawMessage) (string, error) {
	if f.Kind == persons {
		return somePeople(ctx, tx, raw)
	}
	var given *string
	if err := json.Unmarshal(raw, &given); err != nil || given == nil {
		return "", zulipapi.Fail(f.Name + " is not a string")
	}
	text := savable(*given)
	switch f.Kind {
	case paragraph:
		return text, tooLong(f.Name, text, 500)
	case dropdown:
		data, err := readData(json.RawMessage(f.Data))
		if _, ok := data.find(text); err == nil && !ok {
			err = zulipapi.Fail(fmt.Sprintf("'%s' is not a valid choice for '%s'.", text, f.Name))
		}
		return text, err
	case date:
		if day, err := time.Parse(time.DateOnly, text); err != nil || day.Year() == 0 {
			return "", zulipapi.Fail(f.Name + " is not a date")
		}
		return text, nil
	case link:
		if !validLink(text) {
			return "", zulipapi.Fail(f.Name + " is not a URL")
		}
		return text, nil
	case elsewhere:
		if err := tooLong(f.Name, text, 50); err != nil {
			return "", err
		}
		data, err := readData(json.RawMessage(f.Data))
		if err == nil && text != "" && !data.takes(text) {
			err = zulipapi.Fail(f.Name + " is not a URL")
		}
		return text, err
	}
	return text, tooLong(f.Name, text, 50)
}

var oneLabel = regexp.MustCompile(`^[\p{L}\p{N}_-]+$`)

// takes says whether an account leaves the address on the site that it should be on.
func (all entries) takes(name string) bool {
	custom, _ := all.find("url_pattern")
	pattern := custom.text
	if known, ok := Accounts[all.site()]; ok {
		pattern = known.Pattern
	}
	before, after, found := strings.Cut(pattern, username)
	_, host, _ := strings.Cut(before, "://")
	switch {
	case !found || strings.ContainsAny(host, "/?#"):
		return true // text, or a part after the site
	case before == "" && after == "":
		return validLink(name) // the whole address
	}
	return oneLabel.MatchString(name)
}

func somePeople(ctx context.Context, tx pgx.Tx, raw json.RawMessage) (string, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return "", zulipapi.Fail("User IDs is not a list")
	}
	if len(items) > mostPersons {
		return "", zulipapi.Fail(fmt.Sprintf("User IDs is too long (limit: %d people)", mostPersons))
	}
	ids := make([]int64, len(items))
	for i, item := range items {
		var id *int64
		if err := json.Unmarshal(item, &id); err != nil || id == nil {
			return "", zulipapi.Fail(fmt.Sprintf("User IDs[%d] is not an integer", i))
		}
		ids[i] = *id
	}
	rows, err := tx.Query(ctx, "SELECT user_id, active, bot_type IS NOT NULL FROM users WHERE user_id = ANY($1) AND server_bot IS NULL", ids)
	if err != nil {
		return "", err
	}
	type person struct {
		ID          int64
		Active, Bot bool
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[person])
	if err != nil {
		return "", err
	}
	unknown := []string{}
	for _, id := range ids {
		if !slices.ContainsFunc(found, func(p person) bool { return p.ID == id }) {
			unknown = append(unknown, strconv.FormatInt(id, 10))
		}
	}
	if len(unknown) > 0 {
		return "", zulipapi.Fail("Invalid user IDs: " + strings.Join(unknown, ", "))
	}
	for _, p := range found {
		if !p.Active {
			return "", zulipapi.Fail(fmt.Sprintf("User with ID %d is deactivated", p.ID))
		}
		if p.Bot {
			return "", zulipapi.Fail(fmt.Sprintf("User with ID %d is a bot", p.ID))
		}
	}
	return plainJSON(ids)
}

var errManyAnswers = zulipapi.Fail(fmt.Sprintf("Too many profile fields (limit: %d)", mostAnswers))

func mayAnswer(u auth.User, f field) error {
	if !u.Administrator() && !f.Editable {
		return zulipapi.Fail("You are not allowed to change this field. Contact an administrator to update it.")
	}
	return nil
}

// setProfile saves what u says about a person, who may be u. The caller has the lock on
// the administration. If it's someone else, a message tells them.
func setProfile(ctx context.Context, tx pgx.Tx, u, person auth.User, given []answer) error {
	if len(given) == 0 {
		return nil
	}
	if len(given) > mostAnswers {
		return errManyAnswers
	}
	for _, g := range given {
		if g.Value == nil {
			return zulipapi.Fail("value field is missing: Field required")
		}
	}
	all, err := fields(ctx, tx)
	if err != nil {
		return err
	}
	changed := []string{}
	if u.ID != person.ID {
		// An empty answer takes it away. Oneself has an own request for that.
		rest := []answer{}
		for _, g := range given {
			if v := string(g.Value); v != "" && v != "null" && v != `""` && v != "[]" {
				rest = append(rest, g)
				continue
			}
			f, err := clearAnswer(ctx, tx, u, person, all, g.ID)
			if err != nil {
				return err
			}
			if f != "" {
				changed = append(changed, f)
			}
		}
		given = rest
	}
	values := make([]string, len(given))
	for i, g := range given {
		f, err := chosen(all, g.ID)
		if err == nil {
			err = mayAnswer(u, f)
		}
		if err == nil {
			values[i], err = f.text(ctx, tx, g.Value)
		}
		if err != nil {
			return err
		}
	}
	for i, g := range given {
		f, _ := chosen(all, g.ID)
		var html *string
		if f.Kind == shortText || f.Kind == paragraph {
			if html, err = formatted(ctx, tx, values[i]); err != nil {
				return err
			}
		}
		done, err := tx.Exec(ctx, `INSERT INTO profile_values AS v (user_id, field_id, value, rendered) VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id, field_id) DO UPDATE SET value = excluded.value, rendered = excluded.rendered WHERE v.value <> excluded.value`, person.ID, f.ID, values[i], html)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			continue
		}
		if err := tellAnswer(ctx, tx, person.ID, f.ID, &values[i], html); err != nil {
			return err
		}
		changed = append(changed, f.Name)
	}
	if u.ID == person.ID || !person.Active || person.BotType != 0 || len(changed) == 0 {
		return nil
	}
	return notices.Profile(ctx, tx, person.ID, notices.Person{ID: u.ID, Name: u.DisplayName}, changed)
}

// clearAnswer returns the name of the field, if there was an answer.
func clearAnswer(ctx context.Context, tx pgx.Tx, u, person auth.User, all []field, id int64) (string, error) {
	f, err := chosen(all, id)
	if err == nil {
		err = mayAnswer(u, f)
	}
	if err != nil {
		return "", err
	}
	done, err := tx.Exec(ctx, "DELETE FROM profile_values WHERE user_id = $1 AND field_id = $2", person.ID, id)
	if err != nil || done.RowsAffected() == 0 {
		return "", err
	}
	return f.Name, tellAnswer(ctx, tx, person.ID, id, nil, nil)
}

// formatted has only links to what everyone can see: it's the same for all readers.
func formatted(ctx context.Context, tx pgx.Tx, text string) (*string, error) {
	r, err := access.Render(ctx, tx, 0, text)
	if errors.Is(err, markup.ErrLimit) {
		r.HTML, err = "<p>"+html.EscapeString(text)+"</p>", nil
	}
	return &r.HTML, err
}

// tellAnswer says nothing about bots: they have no profile that programs could show.
func tellAnswer(ctx context.Context, tx pgx.Tx, person, field int64, value, html *string) error {
	about := map[string]any{"id": field, "value": value}
	if html != nil && *html != "" {
		about["rendered_value"] = *html
	}
	note, err := plainJSON(about)
	if err == nil {
		_, err = tx.Exec(ctx, "SELECT tell_everyone('realm_user', 'update', $1, 'custom_profile_field', $2) FROM users WHERE user_id = $1 AND bot_type IS NULL", person, note)
	}
	return err
}

// said is an answer in someone's profile, in Zulip's format.
type said struct {
	Value string  `json:"value"`
	HTML  *string `json:"rendered_value,omitempty"`
}

// answers are what the people with these numbers said, as far as reader sees it.
func answers(ctx context.Context, db querier, reader int64, ids []int64) (map[int64]map[int64]said, error) {
	rows, err := db.Query(ctx, "SELECT a.user_id, a.field_id, a.value, a.rendered FROM profile_values a JOIN users u USING (user_id) WHERE a.user_id = ANY($2) AND "+knownTo, reader, ids)
	if err != nil {
		return nil, err
	}
	all := map[int64]map[int64]said{}
	var person, id int64
	var one said
	_, err = pgx.ForEachRow(rows, []any{&person, &id, &one.Value, &one.HTML}, func() error {
		if all[person] == nil {
			all[person] = map[int64]said{}
		}
		all[person][id] = one
		return nil
	})
	return all, err
}

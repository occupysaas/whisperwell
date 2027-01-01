package people

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/zulipapi"
)

// Imported are someone's settings from Zulip as they are saved here.
type Imported struct {
	Values     map[string]any // only what differs from the initial value
	Language   *string
	TimeZone   string
	Visibility int
	Unknown    []string // settings with a value that doesn't exist here
}

// Settings reads them from a row of Zulip's table, where what the API calls by a name can have a number.
func Settings(row func(name string) (any, bool)) Imported {
	in := Imported{Values: map[string]any{}, Visibility: int(settings["email_address_visibility"].initial.(float64))}
	for name, known := range settings {
		value, ok := row(name)
		if !ok {
			continue
		}
		if n, isNumber := value.(float64); isNumber && name == "resolved_topic_notice_auto_read_policy" {
			value = map[float64]any{1: "always", 2: "except_followed", 3: "never"}[n]
		}
		if value == known.initial {
			continue
		}
		if value == nil || !known.valid(value) {
			in.Unknown = append(in.Unknown, name)
			continue
		}
		switch {
		case name == "email_address_visibility":
			in.Visibility = int(value.(float64))
		case name == "timezone":
			in.TimeZone = value.(string)
		case name == "default_language":
			language := value.(string)
			in.Language = &language
		default:
			in.Values[name] = value
		}
	}
	slices.Sort(in.Unknown)
	return in
}

// Formatted is text as HTML that is the same for all readers, for profiles.
func Formatted(ctx context.Context, tx pgx.Tx, text string) (*string, error) {
	return formatted(ctx, tx, text)
}

// ImportedField is a field of profiles that another server had.
type ImportedField struct{ f field }

// NewImportedField says no to a field that nobody could make here.
func NewImportedField(name string, kind int, hint, data string, summary, matching bool) (ImportedField, bool) {
	f := field{Name: name, Kind: kind, Hint: hint, Data: data, Summary: summary, Matching: matching}
	var raw json.RawMessage
	if data != "" {
		raw = json.RawMessage(data)
	}
	read, err := readData(raw)
	return ImportedField{f}, err == nil && f.check(nil, read) == nil
}

// Takes says whether someone could write this in the field, such as a link that is safe to choose.
func (i ImportedField) Takes(ctx context.Context, tx pgx.Tx, value string) (bool, error) {
	if i.f.Kind == persons { // some of them can be away by now
		var ids []int64
		return json.Unmarshal([]byte(value), &ids) == nil && len(ids) <= mostPersons, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return false, err
	}
	_, err = i.f.text(ctx, tx, raw)
	var refused *zulipapi.Error
	if errors.As(err, &refused) {
		return false, nil
	}
	return err == nil, err
}

// ExportedSettings are all settings by name, from what is saved of them, as a row of Zulip's
// tables has them.
func ExportedSettings(saved map[string]any) map[string]any {
	all := map[string]any{}
	for name, known := range settings {
		value, ok := saved[name]
		if !ok || value == nil {
			value = known.initial
		}
		if name == "resolved_topic_notice_auto_read_policy" {
			value = map[any]int{"always": 1, "except_followed": 2, "never": 3}[value]
		}
		all[name] = value
	}
	return all
}

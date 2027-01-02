// Package slackapi says what programs made for Slack expect. contract.json is made from
// Slack's MIT-licensed node-slack-sdk and slack-api-specs: see NOTICE.
package slackapi

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

//go:embed contract.json
var contract []byte

// Method is one of Slack's.
type Method struct {
	Step      string              `json:"step"` // of the roadmap, that builds it
	Source    string              `json:"source"`
	Scopes    []string            `json:"scopes"`
	Arguments map[string]Argument `json:"arguments"`
	OneOf     [][]string          `json:"oneOf"`  // besides the required ones, at least one of these sets
	Answer    map[string]any      `json:"answer"` // without what every answer has
	Errors    []string            `json:"errors"`
}

// Argument is one of a method. In a form, all of them are texts.
type Argument struct {
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Values   []string `json:"values"` // if only these are allowed
}

// Methods are all that are planned, by name.
var Methods = sync.OnceValue(func() map[string]Method {
	var all struct {
		Methods map[string]Method `json:"methods"`
	}
	if err := json.Unmarshal(contract, &all); err != nil {
		panic(err) // the file is built in
	}
	return all.Methods
})

// every answer can have these.
var every = map[string]any{"ok": "boolean", "error": "string", "needed": "string", "provided": "string", "warning": "string",
	"response_metadata": map[string]any{"next_cursor": "string", "messages": []any{"string"}, "warnings": []any{"string"}}}

// Fits says what in an answer a program doesn't expect: a field that Slack doesn't have, or a
// value of another type. It's for tests.
func Fits(method string, answer []byte) error {
	m, ok := Methods()[method]
	if !ok {
		return fmt.Errorf("%s isn't planned", method)
	}
	var got map[string]any
	if err := json.Unmarshal(answer, &got); err != nil {
		return err
	}
	if _, ok := got["ok"].(bool); !ok {
		return fmt.Errorf("%s: it has no ok", method)
	}
	shape := maps.Clone(every)
	maps.Copy(shape, m.Answer)
	return fits(method, shape, got)
}

func fits(at string, shape, got any) error {
	switch want := shape.(type) {
	case map[string]any:
		fields, ok := got.(map[string]any)
		if !ok {
			return fmt.Errorf("%s isn't an object", at)
		}
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			inner, known := want[name]
			if !known {
				if inner, known = want["*"]; !known {
					return fmt.Errorf("%s.%s: Slack has no such field", at, name)
				}
			}
			if err := fits(at+"."+name, inner, fields[name]); err != nil {
				return err
			}
		}
	case []any:
		list, ok := got.([]any)
		if !ok {
			return fmt.Errorf("%s isn't a list", at)
		}
		for n, one := range list {
			if err := fits(fmt.Sprintf("%s[%d]", at, n), want[0], one); err != nil {
				return err
			}
		}
	case string:
		kind := "any"
		switch got.(type) {
		case string:
			kind = "string"
		case float64:
			kind = "number"
		case bool:
			kind = "boolean"
		case nil:
			kind = "null"
		case map[string]any, []any:
			kind = "json"
		}
		if kinds := strings.Split(want, " or "); !slices.Contains(kinds, "any") && !slices.Contains(kinds, kind) {
			return fmt.Errorf("%s is %s, not %s", at, kind, want)
		}
	}
	return nil
}

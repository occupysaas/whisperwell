package server

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// docs/compat/register.md has every field of the API's description, and says what
// this server answers.
func TestRegisterPage(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	page, err := os.ReadFile("../../docs/compat/register.md")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct{ Schema json.RawMessage }
			}
		}
		Components struct{ Schemas map[string]json.RawMessage }
	}
	readJSON(t, "../../api/openapi.json", &contract)
	fields := map[string]bool{}
	var add func(json.RawMessage)
	add = func(data json.RawMessage) {
		var schema struct {
			Ref        string `json:"$ref"`
			AllOf      []json.RawMessage
			Properties map[string]json.RawMessage
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		if schema.Ref != "" {
			add(contract.Components.Schemas[strings.TrimPrefix(schema.Ref, "#/components/schemas/")])
		}
		for _, one := range schema.AllOf {
			add(one)
		}
		for name := range schema.Properties {
			fields[name] = true
		}
	}
	add(contract.Paths["/api/v1/register"]["post"].Responses["200"].Content["application/json"].Schema)
	for _, every := range []string{"result", "msg", "ignored_parameters_unsupported"} { // all answers can have them
		delete(fields, every)
	}

	answer := ada.zulip(200, "POST", "/register", "").body.(object)
	delete(answer, "result")
	delete(answer, "msg")
	row := regexp.MustCompile("(?m)^\\| `([a-z0-9_]+)` \\| (?:`([a-z_]+)`|always|-) \\| (.*) \\|$")
	rows, alone := []string{}, map[string]object{}
	for _, found := range row.FindAllStringSubmatch(string(page), -1) {
		name, kind, says := found[1], found[2], found[3]
		rows = append(rows, name)
		if !fields[name] {
			t.Errorf("the API has no field %s", name)
		}
		delete(fields, name)
		value, ok := answer[name]
		delete(answer, name)
		wanted, none := strings.CutPrefix(says, "None: ")
		switch {
		case none:
			var want any
			if err := json.Unmarshal([]byte(strings.Trim(wanted, "`")), &want); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if !ok || !reflect.DeepEqual(value, want) {
				t.Errorf("%s is %v, and the page says %s", name, value, says)
			}
		case says == "The value":
			if !ok {
				t.Errorf("%s is missing, and the page says that it's there", name)
			}
		case !strings.HasPrefix(says, "Missing until ") && !strings.HasPrefix(says, "Left out: "):
			t.Errorf("%s: what does %q mean?", name, says)
		case ok:
			t.Errorf("%s is %v, and the page says %s", name, value, says)
		}
		if ok && kind != "" {
			if alone[kind] == nil {
				alone[kind] = ada.zulip(200, "POST", "/register", `fetch_event_types=["message","`+kind+`"]`).body.(object)
			}
			if _, ok := alone[kind][name]; !ok {
				t.Errorf("%s doesn't come with %s", name, kind)
			}
		}
	}
	if !slices.IsSorted(rows) {
		t.Error("the fields aren't in order")
	}
	for name := range fields {
		t.Errorf("the page doesn't have %s", name)
	}
	for name := range answer {
		t.Errorf("we answer %s, which neither the API nor the page has", name)
	}
}

// Older programs read who may mention everyone from a number of its own.
func TestWildcardPolicy(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	for group, number := range map[string]float64{"everyone": 1, "members": 2, "fullmembers": 3, "administrators": 5, "nobody": 6, "moderators": 7, "owners": 1} {
		s.exec("UPDATE permissions SET can_mention_many_users_group = system_group('role:" + group + "')")
		equal(t, group, ada.zulip(200, "POST", "/register", form("fetch_event_types", `["realm"]`)).at("realm_wildcard_mention_policy"), any(number))
	}
}

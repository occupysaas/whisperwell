package auth

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/occupysaas/whisperwell/internal/api"
)

func TestReadGroups(t *testing.T) {
	const missing, unusable = api.ProviderSettingsGroupsProblemMissing, api.ProviderSettingsGroupsProblemUnusable
	for _, tt := range []struct {
		name, claims string
		want         string
		problem      api.ProviderSettingsGroupsProblem
	}{
		{"groups", `{"groups":["A"]}`, "[A]", ""},
		{"groups", `{"groups":[]}`, "[]", ""},
		{"groups", `{"groups":{"groups":["A"]}}`, "[]", unusable},
		{"groups", `{"groups":null}`, "[]", missing},
		{"https://example.org/teams", `{"https://example":{"org/teams":["B"]},"https://example.org/teams":["A"]}`, "[A]", ""},
		{"https://example.org/teams", `{"groups":["A"]}`, "[]", missing},
		{"realm_access.roles", `{"realm_access":{"roles":["A","B"]}}`, "[A B]", ""},
		{"realm_access.roles", `{"realm_access":{"roles":["B"]},"realm_access.roles":["A"]}`, "[A]", ""},
		{"realm_access.roles", `{"realm_access":{}}`, "[]", missing},
		{"realm_access.roles", `{"realm_access":["roles"]}`, "[]", missing},
		{"realm_access.roles", `{"realm_access":"roles"}`, "[]", missing},
		{"realm_access.roles", `{"realm_access":{"roles":[1]}}`, "[]", unusable},
		{"resource_access.my.client.roles", `{"resource_access":{"my":{"client":{"roles":["B"]}},"my.client":{"roles":["A"]}}}`, "[A]", ""},
		{"https://example.org/access.teams", `{"https://example.org/access":{"teams":["A"]}}`, "[A]", ""},
		{".", `{"":{"":["A"]}}`, "[]", missing},
		{"a.", `{"a":{"":["A"]}}`, "[]", missing},
	} {
		var claims map[string]any
		if err := json.Unmarshal([]byte(tt.claims), &claims); err != nil {
			t.Fatal(err)
		}
		var person identity
		person.readGroups(claims, tt.name)
		if got := fmt.Sprint(person.groups); got != tt.want || person.groupsProblem != tt.problem || (person.groups == nil) != (tt.problem != "") {
			t.Errorf("%s in %s = %s, %q; want %s, %q", tt.name, tt.claims, got, person.groupsProblem, tt.want, tt.problem)
		}
	}
}

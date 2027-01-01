package parity

import (
	"encoding/json"
	"testing"
)

// On a new server a field's number can be its place in the list by chance.
func TestOrderOfFields(t *testing.T) {
	c := cleaner{names: newNames(), org: &Organization{URL: "https://made-up.example.com", Realm: "made-up"}}
	field := func(id, order string) any {
		n, _ := json.Number(id).Int64()
		if err := c.names.add("field", n, "number "+id); err != nil {
			t.Fatal(err)
		}
		return map[string]any{"id": json.Number(id), "order": json.Number(order), "field_data": "", "name": "n" + id}
	}
	for _, list := range []struct {
		fields []any
		want   []string
	}{
		{[]any{field("5", "0"), field("7", "1"), field("4", "2"), field("3", "3"), field("8", "8")}, []string{"0", "1", "2", "3", "as it was made"}},
		// One before it was deleted, so its number isn't its place in the list either.
		{[]any{field("5", "0"), field("7", "2"), field("6", "3"), field("4", "4")}, []string{"0", "2", "3", "4"}},
		{[]any{field("3", "3"), field("4", "4")}, []string{"as it was made", "as it was made"}},
	} {
		got, err := c.value("custom_fields", list.fields)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range list.want {
			if order := text(got.([]any)[i].(map[string]any)["order"]); order != want && order != `"`+want+`"` {
				t.Errorf("the order of field %d is %s, not %s", i, order, want)
			}
		}
	}
}

package mail

import "testing"

func TestIntegerForms(t *testing.T) {
	for _, tc := range []struct {
		code, forms string
		n           int
		want        string
	}{
		{"ja", "only", 22, "only"},
		{"pl", "one | few | many", 22, "few"},
		{"pl", "one | few | many", 12, "many"},
		{"sl", "one | two | few | other", 102, "two"},
		{"sl", "one | two | few | other", 103, "few"},
		{"he", "one | two | other", 20, "other"},
	} {
		if got := form(tc.code, tc.forms, tc.n); got != tc.want {
			t.Errorf("%s %d got %q, want %q", tc.code, tc.n, got, tc.want)
		}
	}
}

func TestCatalogFallback(t *testing.T) {
	if Known("notes") || Known("languages") || !Known("pt-BR") {
		t.Fatal("only listed catalogs are languages")
	}
	all := map[string]map[string]string{"ja": {}, "en": {"items": "{count} item | {count} items"}}
	if got := translate(all, "ja", "items", 1); got != "{count} item" {
		t.Fatal(got)
	}
}

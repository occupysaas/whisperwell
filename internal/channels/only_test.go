package channels

import "testing"

func TestOnlyOne(t *testing.T) {
	there := map[string]*found{"tea": {id: 2, name: "Tea"}}
	if err := onlyOne(t.Context(), there); err != nil {
		t.Error(err)
	}
	if err := onlyOne(Only(t.Context(), 2), there); err != nil {
		t.Error(err)
	}
	// It was renamed, and another channel has the name, or none.
	if onlyOne(Only(t.Context(), 1), there) == nil || onlyOne(Only(t.Context(), 1), nil) == nil {
		t.Error("another channel is taken")
	}
}

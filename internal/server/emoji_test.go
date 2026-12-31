package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestEmojiNames(t *testing.T) {
	t.Parallel()
	_, ada, _, _, _ := newPeopleSite(t)
	address := ada.zulip(200, "POST", "/register", form("event_types", `["realm"]`)).at("server_emoji_data_url").(string)
	res, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var data struct {
		Names map[string][]string `json:"code_to_names"`
	}
	if err := json.NewDecoder(res.Body).Decode(&data); err != nil {
		t.Fatal(err)
	}
	equal(t, "names", strings.Join(data.Names["1f44d"], " "), "+1 like thumbs_up")
	equal(t, "kept", res.Header.Get("Cache-Control"), "public, max-age=31536000, immutable")
}

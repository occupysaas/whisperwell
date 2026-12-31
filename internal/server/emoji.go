package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"github.com/occupysaas/whisperwell/internal/markup"
)

// emojiData is Zulip's file with the names of emoji, and its address. The address
// changes with the names, so browsers keep the file.
var emojiData = sync.OnceValues(func() (path string, data []byte) {
	data, _ = json.Marshal(map[string]any{"code_to_names": markup.EmojiNames()}) // only text
	sum := sha256.Sum256(data)
	return fmt.Sprintf("/emoji/%x.json", sum[:8]), data
})

func serveEmoji(mux *http.ServeMux) {
	path, data := emojiData()
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("Access-Control-Allow-Origin", "*") // for programs in a browser
		_, _ = w.Write(data)
	})
}

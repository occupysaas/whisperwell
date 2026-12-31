package server

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/people"
)

func TestPicturesOfPeople(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	stranger := &client{site: s, http: &http.Client{}}
	drawnFor := func(id, size string) string { return people.Pictures + "user-" + id + size + ".png" }
	own := func(c *client) string {
		return fmt.Sprint(c.zulip(200, "GET", "/users/me", "").at("avatar_url"))
	}
	shown := func(c *client, at string, side int) image.Image {
		t.Helper()
		status, h, data := c.open(http.MethodGet, at, nil)
		if status != 200 || h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: %d %v", at, status, h)
		}
		m, err := png.Decode(bytes.NewReader(data))
		if err != nil || m.Bounds().Dx() != side || m.Bounds().Dy() != side {
			t.Fatalf("%s: %v %v", at, m.Bounds(), err)
		}
		return m
	}

	// Without a picture there's one that the server draws. Anyone may see it.
	drawn := own(ada)
	equal(t, "drawn", drawn, drawnFor(s.ada, ""))
	shown(stranger, drawn, 100)
	shown(stranger, drawnFor(s.ada, "-medium"), 500)
	shown(stranger, drawnFor("999999", ""), 100) // nobody, which it doesn't say
	for _, name := range []string{"user-0.png", "user-1.jpg", "user-99999999999999999999.png", strings.Repeat("a", 40) + ".png", "..%2Favatar.png"} {
		if status, _, _ := stranger.open(http.MethodGet, people.Pictures+name, nil); status != 404 {
			t.Errorf("%s: %d", name, status)
		}
	}

	queue := fmt.Sprint(mei.zulip(200, "POST", "/register", form("event_types", `["realm_user"]`)).at("queue_id"))
	wide := image.NewRGBA(image.Rect(0, 0, 900, 300)) // red, with a green square in the middle
	for y := range 300 {
		for x := range 900 {
			c := color.RGBA{R: 255, A: 255}
			if x >= 300 && x < 600 {
				c = color.RGBA{G: 255, A: 255}
			}
			wide.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, wide); err != nil {
		t.Fatal(err)
	}
	put := func(status int, parts ...filePart) reply {
		t.Helper()
		return mei.postFilesTo("/json/users/me/avatar", status, parts...)
	}
	first := fmt.Sprint(put(200, filePart{name: "me.png", kind: "image/png", body: b.Bytes()}).at("avatar_url"))
	equal(t, "mine", own(mei), first)
	for at, side := range map[string]int{first: 100, strings.TrimSuffix(first, ".png") + "-medium.png": 500} {
		m := shown(stranger, at, side)
		for _, p := range []image.Point{{0, 0}, {side - 1, side - 1}, {side / 2, side / 2}} {
			if r, g, _, _ := m.At(p.X, p.Y).RGBA(); r > 0x400 || g < 0xfb00 {
				t.Errorf("%s at %v: %v", at, p, m.At(p.X, p.Y))
			}
		}
	}
	channel := s.newChannel(mei, "Pictures")
	id := mei.say(channel, "me", "hello")
	equal(t, "beside a message", ada.zulip(200, "GET", "/messages/"+id, "").at("message", "avatar_url"), first)

	// Another one has another address, and the old one ends.
	second := fmt.Sprint(put(200, filePart{name: "me.png", kind: "image/png", body: b.Bytes()}).at("avatar_url"))
	if status, _, _ := stranger.open(http.MethodGet, first, nil); status != 404 || first == second {
		t.Errorf("the old one: %d", status)
	}
	for want, parts := range map[string][]filePart{
		"You must upload exactly one avatar.":                     {{name: "a.png", body: b.Bytes()}, {name: "b.png", body: b.Bytes()}},
		"Invalid image format":                                    {{name: "a.svg", kind: "image/svg+xml", body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")}},
		"Uploaded file is larger than the allowed limit of 5 MiB": {{name: "a.png", body: make([]byte, 5<<20+1)}},
		"Could not decode image; did you upload an image file?":   {{name: "a.png", kind: "image/png", body: b.Bytes()[:99]}},
	} {
		equal(t, want, put(400, parts...).at("msg"), want)
	}
	equal(t, "still", own(mei), second)

	// The limit for files isn't the one for pictures.
	small := 0
	noFiles := newFileSite(t, &small, nil)
	noFiles.signIn("ada@example.com").postFilesTo("/json/users/me/avatar", 200, filePart{name: "me.png", kind: "image/png", body: b.Bytes()})

	// Removing it twice is one change.
	none := drawnFor(s.mei, "")
	for range 2 {
		equal(t, "removed", mei.zulip(200, "DELETE", "/users/me/avatar", "").at("avatar_url"), none)
	}
	equal(t, "none", own(mei), none)
	equal(t, "left", s.count("SELECT count(*) FROM user_pictures"), 0)
	// Events say how it is when they are read.
	var told []string
	last := "-1"
	for len(told) < 3 {
		var all []any
		all, last = mei.nextEvents(queue, last)
		for _, e := range all {
			if person, ok := e.(map[string]any)["person"].(map[string]any); ok && person["avatar_url"] != nil {
				told = append(told, fmt.Sprint(person["avatar_version"], " ", person["avatar_url"] == person["avatar_url_medium"]))
			}
		}
	}
	equal(t, "events", strings.Join(told, ", "), "4 false, 4 false, 4 false")
}

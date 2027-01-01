package previews

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReadSites(t *testing.T) {
	sites, err := ReadSites(" https://Issues.example.com/, http://10.0.0.5:8080 ,")
	if err != nil || fmt.Sprint(sites) != "[https://issues.example.com:443 http://10.0.0.5:8080]" {
		t.Errorf("%v %v", sites, err)
	}
	for _, bad := range []string{"issues.example.com", "ftp://example.com", "https://example.com/path", "https://me@example.com", "https://", "https://example.com?x"} {
		if _, err := ReadSites(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestRead(t *testing.T) {
	for _, tt := range []struct{ name, page, title, text, picture string }{
		{"open graph first", `<title>Plain</title><meta name="description" content="plain words"><meta property="og:title" content="Tea &amp; biscuits"><meta property="og:description" content="Which ones?"><meta property="og:image" content="/tea.png">`, "Tea & biscuits", "Which ones?", "/tea.png"},
		{"without it", "<title>\n Tea\n  time </title><META NAME=Description CONTENT='for  all'>", "Tea time", "for all", ""},
		{"only what the head says", `<title>Tea</title><h1>Large</h1><p>Words</p>`, "Tea", "", ""},
		{"a name that isn't a title", `<meta name="title" content="No"><p>Words</p>`, "", "", ""},
		{"asks to sign in", `<title>Issues</title><meta name="description" content="x"><form><input type="Password"></form>`, "", "", ""},
		{"markup stays text", `<title>&lt;img src=x onerror=alert(1)&gt;</title>`, "<img src=x onerror=alert(1)>", "", ""},
		{"turned around", "<title>a\u202eb\u2066c\u0007</title>", "abc", "", ""},
		{"in a script", `<script>"<title>No</title>"</script><title>Yes</title>`, "Yes", "", ""},
	} {
		if p, picture := read([]byte(tt.page), "text/html; charset=utf-8"); p.title != tt.title || p.description != tt.text || picture != tt.picture {
			t.Errorf("%s: %q %q %q", tt.name, p.title, p.description, picture)
		}
	}
	if p, _ := read([]byte("<title>Caf\xe9</title>"), "text/html; charset=iso-8859-1"); p.title != "Café" {
		t.Errorf("another character set: %q", p.title)
	}
	if got := line(strings.Repeat("ä", 300), 200); len([]rune(got)) != 200 || !strings.HasSuffix(got, "ä…") {
		t.Errorf("a long title: %q", got)
	}
}

// pages is a site on this computer.
func pages(t *testing.T) (site *httptest.Server, asked *atomic.Int32) {
	t.Helper()
	asked = new(atomic.Int32)
	mux := http.NewServeMux()
	page := func(path, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(body))
		})
	}
	page("/tea", `<title>Tea</title><meta property="og:description" content="All about it"><meta property="og:image" content="pot.png">`)
	page("/app", `<title>App</title>`)
	page("/large", `<title>Large</title><meta name=description content=x>`+strings.Repeat("<p>more</p>", 300_000)+`<title>Never read</title><input type=password>`)
	page("/behind", strings.Repeat("<p>more</p>", 300_000)+`<title>Behind</title><meta name=description content=x>`)
	page("/fake", `<title>Fake</title><meta name=description content=x><meta property="og:image" content="/tea">`)
	page("/inside", `<title>Inside</title><meta name=description content=x><meta property="og:image" content="http://127.0.0.1:1/secret.png">`)
	mux.HandleFunc("/pot.png", func(w http.ResponseWriter, _ *http.Request) {
		_ = png.Encode(w, image.NewGray(image.Rect(0, 0, 1000, 500)))
	})
	mux.HandleFunc("/there", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/tea", http.StatusFound) })
	mux.HandleFunc("/round", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/round", http.StatusFound) })
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
	})
	mux.HandleFunc("/data", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"title":"<title>No</title>"}`)) })
	site = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		for _, name := range []string{"Cookie", "Authorization", "Referer"} {
			if r.Header.Get(name) != "" {
				t.Errorf("%s sent %s", r.URL, name)
			}
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(site.Close)
	return site, asked
}

func TestOpen(t *testing.T) {
	site, _ := pages(t)
	sites, err := ReadSites(site.URL)
	if err != nil {
		t.Fatal(err)
	}
	f := newFetcher(sites, "test")
	for path, title := range map[string]string{"/tea": "Tea", "/there": "Tea", "/large": "Large", "/fake": "Fake", "/inside": "Inside", "/app": "", "/behind": "", "/data": ""} {
		p, err := f.open(t.Context(), site.URL+path)
		if err != nil || p.title != title {
			t.Errorf("%s: %q %v", path, p.title, err)
		}
		if pictured := path == "/tea" || path == "/there"; (p.picture != nil) != pictured {
			t.Errorf("%s: a picture of %d bytes", path, len(p.picture))
		}
	}
	p, err := f.open(t.Context(), site.URL+"/tea")
	if err != nil {
		t.Fatal(err)
	}
	if c, _, err := image.DecodeConfig(bytes.NewReader(p.picture)); err != nil || c.Width != 320 || c.Height != 160 {
		t.Errorf("the picture is %dx%d: %v", c.Width, c.Height, err)
	}
	for _, path := range []string{"/round", "/missing"} {
		if _, err := f.open(t.Context(), site.URL+path); err == nil {
			t.Errorf("%s was accepted", path)
		}
	}
}

// What isn't listed is never asked, however someone gets there.
func TestStaysOut(t *testing.T) {
	inside, asked := pages(t)
	entry, _ := pages(t)
	at, _ := url.Parse(inside.URL)
	sites, err := ReadSites(entry.URL)
	if err != nil {
		t.Fatal(err)
	}
	f := newFetcher(sites, "test")
	for _, address := range []string{
		inside.URL + "/tea", "http://localhost:" + at.Port() + "/tea", "http://[::ffff:127.0.0.1]:" + at.Port() + "/tea", "http://2130706433:" + at.Port() + "/tea",
		entry.URL + "/away?to=" + url.QueryEscape(inside.URL+"/tea"), entry.URL + "/away?to=" + url.QueryEscape("file:///etc/passwd"),
		entry.URL + "/away?to=" + url.QueryEscape("http://me:secret@"+strings.TrimPrefix(entry.URL, "http://")+"/tea"),
		"http://169.254.169.254/latest/meta-data/", "file:///etc/passwd",
	} {
		if p, err := f.open(t.Context(), address); err == nil {
			t.Errorf("%s was opened: %q", address, p.title)
		}
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("the site inside was asked %d times", n)
	}
}

// The dialer's own question, for addresses that a test can't reach.
func TestPorts(t *testing.T) {
	for to, allowed := range map[string]bool{"8.8.8.8:443": true, "8.8.8.8:80": true, "8.8.8.8:22": false, "8.8.8.8:8080": false, "10.0.0.1:443": false, "127.0.0.1:80": false, "169.254.169.254:80": false} {
		if (internetOnly(netip.MustParseAddrPort(to)) == nil) != allowed {
			t.Errorf("%s: allowed is not %v", to, allowed)
		}
	}
}

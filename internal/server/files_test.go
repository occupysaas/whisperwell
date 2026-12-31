package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

// A missing file and one the person may not open are this page, for a browser.
const notFoundPage = "<!DOCTYPE html>\n<title>Not found</title>\n<p>This file does not exist or has been deleted.</p>\n"

func mib(n int) *int { return &n }

// newFileSite is newSite with the upload limits set. Nil is the default.
func newFileSite(t *testing.T, maxMiB, quotaMiB *int) *site {
	t.Helper()
	db := storetest.New(t)
	handler, err := New(Config{App: fstest.MapFS{}, DB: db, Live: runLive(t, db), Files: &files.Service{MaxMiB: maxMiB, QuotaMiB: quotaMiB}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s := &site{t: t, url: srv.URL, db: db}
	s.ada = s.addUser("ada@example.com", "Ada Bello", auth.Owner)
	s.mei = s.addUser("mei@example.com", "Mei Tanaka", auth.Member)
	return s
}

func TestFileAccess(t *testing.T) {
	t.Parallel()
	s := newFileSite(t, nil, nil)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	add := func(email, name string, role auth.Role) (string, *client) {
		id := s.addUser(email, name, role)
		return id, s.signIn(email)
	}
	leftID, left := add("left@example.com", "Left", auth.Member)
	laterID, later := add("later@example.com", "Later", auth.Member)
	guestID, guest := add("guest@example.com", "Guest", auth.Guest)
	goneID, gone := add("gone@example.com", "Gone", auth.Member)
	outID, outsider := add("out@example.com", "Out", auth.Member)
	thirdID, third := add("third@example.com", "Third", auth.Member)

	secret := s.newChannel(ada, "Secret", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(secret, s.ada, s.mei, leftID, guestID, goneID)
	open := s.newChannel(ada, "Open")
	s.putIn(open, outID, thirdID)
	// Private, so a public channel doesn't hand the file to everyone who can read it.
	shared := s.newChannel(ada, "Shared", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(shared, s.mei, thirdID)

	reg := ada.zulip(200, "POST", "/register", form("event_types", "[]", "fetch_event_types", `["realm"]`))
	equal(t, "max file", reg.at("max_file_upload_size_mib"), float64(100))
	equal(t, "quota", reg.at("realm_upload_quota_mib"), nil)
	ada.refused("Invalid attachment", "GET", "/thumbnail/status/1/ab/abcdefghijklmnopqrstuvwx/a.png", "")

	const body = "hello notes\n"
	sent := ada.postFiles(200, filePart{name: "notes.txt", kind: "text/plain", body: []byte(body)})
	fileURL, display := uploaded(t, sent)
	if display != "notes.txt" || sent.at("uri") != fileURL {
		t.Fatalf("upload = %v", sent.body)
	}
	thumb := "/user_uploads/thumbnail" + strings.TrimPrefix(fileURL, "/user_uploads") + "/840x560.jpg"
	download := "/user_uploads/download" + strings.TrimPrefix(fileURL, "/user_uploads")

	// Before it is in a message, only the person who uploaded it can open it.
	ada.sees(fileURL, body)
	ada.sees(download, body)
	for _, c := range []*client{mei, left, guest, gone, later, outsider, third} {
		c.missing(fileURL)
		c.missing(download)
		if msg := c.zulip(404, "GET", fileURL, "").at("msg"); msg != "File not found" {
			t.Errorf("temporary address before the message: %v", msg)
		}
	}
	ada.missing(thumb) // a preview is the same answer as a missing file until previews exist
	for _, path := range []string{fileURL, download, thumb, "/user_uploads/1/ab/abcdefghijklmnopqrstuvwx/missing.txt", "/user_uploads/2/ab/abcdefghijklmnopqrstuvwx/notes.txt"} {
		s.anonymous().missing(path)
		mei.missing(path)
	}
	s.anonymous().want(401, "GET", "/json"+fileURL, "")

	msg := ada.say(secret, "notes", "see "+linkTo(fileURL))
	meiURL := tempURL(t, mei, fileURL)
	leftURL := tempURL(t, left, fileURL)
	goneURL := tempURL(t, gone, fileURL)
	tempURL(t, guest, fileURL)
	tempURL(t, ada, fileURL)
	for _, c := range []*client{ada, mei, left, guest, gone} {
		c.sees(fileURL, body)
		c.sees(download, body)
	}
	for _, who := range []struct {
		name string
		c    *client
	}{{"later", later}, {"outsider", outsider}, {"third", third}} {
		who.c.missing(fileURL)
		if who.c.zulip(404, "GET", fileURL, "").at("msg") != "File not found" {
			t.Errorf("%s was told about a file", who.name)
		}
	}
	// A preview is the same answer as a missing file until previews exist.
	ada.missing(thumb)

	left.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Secret")))
	s.deactivate(goneID)
	for _, c := range []*client{left, later, outsider, third} {
		c.missing(fileURL)
		c.missing(download)
	}
	gone.missing(fileURL) // a deactivated session is the signed-out path
	gone.want(401, "GET", "/json"+fileURL, "")
	mei.sees(fileURL, body)
	guest.sees(fileURL, body)
	if status, _, got := s.anonymous().open(http.MethodGet, meiURL, nil); status != 200 || string(got) != body {
		t.Fatalf("temporary address without a cookie = %d %q", status, got)
	}
	for _, path := range []string{leftURL, goneURL} {
		status, _, got := s.anonymous().open(http.MethodGet, path, nil)
		if status != 400 || !bytes.Contains(got, []byte("Invalid token")) {
			t.Fatalf("old temporary address = %d %q", status, got)
		}
	}

	// Pasting an address does not give it away. The sender isn't told it exists.
	outsider.say(open, "copied", "see "+linkTo(fileURL))
	third.missing(fileURL)
	outsider.missing(fileURL)
	mei.say(shared, "copied", "see "+linkTo(fileURL))
	third.sees(fileURL, body)
	tempURL(t, third, fileURL)
	outsider.missing(fileURL)
	if outsider.zulip(404, "GET", fileURL, "").at("msg") != "File not found" {
		t.Fatal("the person who pasted the address was told whether it exists")
	}
	s.putIn(secret, laterID)
	later.missing(fileURL) // protected history: joining later doesn't open the old file
	if later.zulip(404, "GET", fileURL, "").at("msg") != "File not found" {
		t.Fatal("someone who joined later was told about the file")
	}
	left.missing(fileURL)
	guest.sees(fileURL, body)

	if n := s.ties(ada.say(secret, "twice", linkTo(fileURL)+" "+linkTo(fileURL)), fileURL); n != 1 {
		t.Fatalf("one file twice is %d links", n)
	}
	// Until M3 the formatter doesn't say which links are real, so one in code counts.
	if n := s.ties(ada.say(secret, "code", "```\n"+fileURL+"\n```"), fileURL); n != 0 {
		t.Fatalf("a link in code is %d links", n)
	}
	if n := s.ties(ada.say(secret, "period", linkTo(fileURL)+"."), fileURL); n != 1 {
		t.Fatalf("a file at the end of a sentence linked the file %d times", n)
	}
	if n := s.ties(ada.say(secret, "query", linkTo(fileURL+"?x=1")), fileURL); n != 1 {
		t.Fatalf("a query linked the file %d times", n)
	}
	if n := s.ties(ada.say(secret, "part", linkTo(fileURL+"#part")), fileURL); n != 1 {
		t.Fatalf("a fragment linked the file %d times", n)
	}
	if n := s.ties(ada.say(secret, "absolute", linkTo(s.url+fileURL)), fileURL); n != 1 {
		t.Fatalf("the site's own address linked the file %d times", n)
	}
	if n := s.ties(ada.say(secret, "not", "not"+s.url+fileURL), fileURL); n != 0 {
		t.Fatalf("text before the address linked the file %d times", n)
	}
	evil := strings.Replace(s.url, "://", "://", 1)
	if u, err := url.Parse(s.url); err == nil {
		evil = u.Scheme + "://" + u.Host + ".evil" + fileURL
	}
	if n := s.ties(ada.say(secret, "evil", evil), fileURL); n != 0 {
		t.Fatalf("another host linked the file %d times", n)
	}
	parts := strings.Split(fileURL, "/")
	parts[3] = strings.ToUpper(parts[3])
	if n := s.ties(ada.say(secret, "hex", linkTo(strings.Join(parts, "/"))), fileURL); n != 1 {
		t.Fatalf("the hex directory in capitals linked the file %d times", n)
	}
	if n := s.ties(ada.tell(s.mei, "file "+linkTo(fileURL)), fileURL); n != 1 {
		t.Fatalf("a direct message linked the file %d times", n)
	}

	kept := s.one("INSERT INTO files (uploaded_by, name, created_at) VALUES ($1, 'kept', now()) RETURNING id::text", s.ada)
	if ada.zulip(400, "DELETE", "/attachments/"+kept, "").at("msg") != "Invalid attachment" || s.one("SELECT count(*)::text FROM files WHERE id = $1", kept) != "1" {
		t.Fatal("a file kept for something else was treated as an attachment")
	}
	if ada.zulip(400, "DELETE", "/attachments/999999", "").at("msg") != "Invalid attachment" {
		t.Fatal("a missing attachment was distinguished")
	}
	id := number(ada.zulip(200, "GET", "/attachments", "").at("attachments", 0, "id"))
	if mei.zulip(400, "DELETE", "/attachments/"+id, "").at("msg") != "Invalid attachment" {
		t.Fatal("someone else could delete the file")
	}
	own := tempURL(t, ada, fileURL)
	ada.zulip(200, "DELETE", "/attachments/"+id, "")
	ada.missing(fileURL)
	mei.missing(fileURL)
	third.missing(fileURL)
	if status, _, got := s.anonymous().open(http.MethodGet, own, nil); status != 400 || !bytes.Contains(got, []byte("Invalid token")) {
		t.Fatalf("temporary address of a deleted file = %d %q", status, got)
	}
	if !strings.Contains(ada.zulip(200, "GET", "/messages/"+msg, "").at("raw_content").(string), fileURL) {
		t.Fatal("deleting the file changed the message")
	}
	if s.ties(msg, fileURL) != 0 {
		t.Fatal("the message still has the file")
	}
}

func TestFileBytes(t *testing.T) {
	t.Parallel()
	s := newFileSite(t, nil, nil)
	ada := s.signIn("ada@example.com")
	const body = "hello notes\n"
	fileURL, _ := uploaded(t, ada.postFiles(200, filePart{name: `say "hi" 日.txt`, kind: "text/plain", body: []byte(body)}))
	before := s.counts()
	status, hdr, got := ada.open(http.MethodGet, fileURL, nil)
	if status != 200 || string(got) != body {
		t.Fatalf("GET = %d %q", status, got)
	}
	wantSecurity(t, hdr)
	if hdr.Get("Content-Type") != "text/plain" || hdr.Get("Last-Modified") != "" {
		t.Errorf("type %q modified %q", hdr.Get("Content-Type"), hdr.Get("Last-Modified"))
	}
	kind, params, err := mime.ParseMediaType(hdr.Get("Content-Disposition"))
	if err != nil || kind != "inline" || params["filename"] != `say "hi" 日.txt` || strings.Contains(hdr.Get("Content-Disposition"), "\n") {
		t.Errorf("disposition %q (%v)", hdr.Get("Content-Disposition"), err)
	}
	status, hdr, got = ada.open(http.MethodHead, fileURL, nil)
	if status != 200 || len(got) != 0 {
		t.Fatalf("HEAD = %d %q", status, got)
	}
	wantSecurity(t, hdr)
	status, hdr, got = ada.open(http.MethodGet, fileURL, http.Header{"Range": {"bytes=0-3"}})
	if status != http.StatusPartialContent || string(got) != "hell" || !strings.HasPrefix(hdr.Get("Content-Range"), "bytes 0-3/") {
		t.Fatalf("range = %d %q %q", status, hdr.Get("Content-Range"), got)
	}
	wantSecurity(t, hdr)
	if got := s.counts(); got != before {
		t.Fatalf("GET changed the database: %s, was %s", got, before)
	}

	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0}
	pic, _ := uploaded(t, ada.postFiles(200, filePart{name: "pic.png", kind: "text/plain", body: png}))
	_, hdr, _ = ada.open(http.MethodGet, pic, nil)
	if hdr.Get("Content-Type") != "image/png" || !strings.HasPrefix(hdr.Get("Content-Disposition"), "inline") {
		t.Errorf("png declared as text: %q %q", hdr.Get("Content-Type"), hdr.Get("Content-Disposition"))
	}
	_, hdr, _ = ada.open(http.MethodGet, "/user_uploads/download"+strings.TrimPrefix(pic, "/user_uploads"), nil)
	if !strings.HasPrefix(hdr.Get("Content-Disposition"), "attachment") {
		t.Errorf("download of a picture: %q", hdr.Get("Content-Disposition"))
	}
	page, _ := uploaded(t, ada.postFiles(200, filePart{name: "page.png", kind: "image/png", body: []byte("<html><script>alert(1)</script></html>")}))
	_, hdr, _ = ada.open(http.MethodGet, page, nil)
	if hdr.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(hdr.Get("Content-Disposition"), "attachment") {
		t.Errorf("html as a picture: %q %q", hdr.Get("Content-Type"), hdr.Get("Content-Disposition"))
	}
	text, _ := uploaded(t, ada.postFiles(200, filePart{name: "note.png", kind: "image/png", body: []byte("hello")}))
	_, hdr, _ = ada.open(http.MethodGet, text, nil)
	if hdr.Get("Content-Type") == "image/png" {
		t.Errorf("text declared as a picture was served as %q", hdr.Get("Content-Type"))
	}

	address := tempURL(t, ada, fileURL)
	token := strings.TrimPrefix(address, "/user_uploads/temporary/")
	token, _, _ = strings.Cut(token, "/")
	token, err = url.PathUnescape(token)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %q: %v", token, err)
	}
	sum := sha256.Sum256(raw)
	if s.one(`SELECT (token_hash = $1 AND token_hash <> $2 AND length(token_hash) = 32
		AND expires_at > now() + interval '30 seconds' AND expires_at < now() + interval '90 seconds')::text
		FROM file_links WHERE token_hash = $1`, sum[:], raw) != "true" {
		t.Fatal("the token was not stored as its hash, for about 60 seconds")
	}
	for range 2 {
		if status, _, got := s.anonymous().open(http.MethodGet, address, nil); status != 200 || string(got) != body {
			t.Fatalf("temporary GET = %d %q", status, got)
		}
	}
	status, hdr, got = s.anonymous().open(http.MethodHead, address, nil)
	if status != 200 || len(got) != 0 {
		t.Fatalf("temporary HEAD = %d %q", status, got)
	}
	wantSecurity(t, hdr)
	status, hdr, got = s.anonymous().open(http.MethodHead, "/user_uploads/temporary/not-a-token/notes.txt", nil)
	if status != 400 || len(got) != 0 || !strings.Contains(hdr.Get("Content-Type"), "application/json") {
		t.Fatalf("HEAD bad token = %d %q %q", status, hdr.Get("Content-Type"), got)
	}
	wrong := strings.TrimSuffix(address, "/") // already has a name
	if i := strings.LastIndex(address, "/"); i > 0 {
		wrong = address[:i] + "/other.txt"
	}
	if msg := s.anonymous().want(400, "GET", wrong, "").at("msg"); msg != "Invalid token" {
		t.Fatalf("wrong name: %v", msg)
	}
	after := s.counts()
	ada.open(http.MethodGet, fileURL, nil)
	ada.open(http.MethodHead, fileURL, nil)
	s.anonymous().open(http.MethodGet, address, nil)
	if got := s.counts(); got != after {
		t.Fatalf("GET changed the database: %s, was %s", got, after)
	}
}

func TestFileUploads(t *testing.T) {
	t.Parallel()
	s := newFileSite(t, nil, nil)
	ada := s.signIn("ada@example.com")
	if ada.zulip(400, "POST", "/user_uploads", "").at("msg") != "You must specify a file to upload" {
		t.Fatal("a request without a file was accepted")
	}
	if ada.postFiles(400, filePart{name: "a.txt", body: []byte("a")}, filePart{name: "b.txt", body: []byte("b")}).at("msg") != "You may only upload one file at a time" {
		t.Fatal("two files were accepted")
	}
	if s.count("SELECT count(*) FROM files WHERE created_at IS NOT NULL OR path IS NOT NULL") != 0 {
		t.Fatal("a refused upload left a file")
	}
	for _, tt := range []struct{ name, display, urlName string }{
		{"a b.txt", "a b.txt", "a-b.txt"},
		{"../../etc/passwd", "passwd", "passwd"},
		{"", "file", "uploaded-file"},
		{"a@b", "a@b", "ab"},
		{"notes.info", "notes.info", "notes.info-file"},
	} {
		fileURL, display := uploaded(t, ada.postFiles(200, filePart{name: tt.name, kind: "text/plain", body: []byte("x")}))
		if display != tt.display || !strings.HasSuffix(fileURL, "/"+tt.urlName) {
			t.Errorf("%q: url %s name %s", tt.name, fileURL, display)
		}
	}

	// A whole file, and then something wrong: nothing stays of it.
	before := s.counts()
	file := "--x\r\nContent-Disposition: form-data; name=\"f\"; filename=\"a.txt\"\r\n\r\nhello\r\n"
	field := "--x\r\nContent-Disposition: form-data; name=\"n\"\r\n\r\n"
	ada.postRaw(400, "multipart/form-data; boundary=x", []byte(file+field+"cut off"))
	ada.postRaw(413, "multipart/form-data; boundary=x", []byte(file+strings.Repeat(field+strings.Repeat("a", 300_000)+"\r\n", 4)+"--x--\r\n"))
	equal(t, "after refused forms", s.counts(), before)

	stoppedSite := newFileSite(t, nil, nil)
	stopped := stoppedSite.signIn("ada@example.com")
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, err := mw.CreatePart(fileHeader("half.txt"))
		if err == nil {
			_, err = part.Write([]byte("hello"))
		}
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = pw.Close() // no closing boundary: the upload stops
	}()
	status, data, err := stopped.postPipe(pr, mw.FormDataContentType())
	if err != nil || status != 400 || !bytes.Contains(data, []byte("The upload stopped.")) {
		t.Fatalf("stopped = %d %s %v", status, data, err)
	}
	if stoppedSite.count("SELECT count(*) FROM files") != 0 {
		t.Fatal("a stopped upload left a row")
	}

	limited := newFileSite(t, mib(1), nil)
	who := limited.signIn("ada@example.com")
	big := who.postFiles(400, filePart{name: "big.bin", body: bytes.Repeat([]byte("a"), 1<<20+1)})
	if big.at("msg") != "File is larger than this server's configured maximum upload size (1 MiB)." {
		t.Fatalf("too large: %v", big.at("msg"))
	}

	off := newFileSite(t, mib(0), mib(0))
	person := off.signIn("ada@example.com")
	// A huge body is not sent here: the handler answers before reading it, and a
	// client that keeps writing can stall against a server that doesn't read.
	if msg := person.postFiles(400, filePart{name: "a.txt", body: []byte("a")}).at("msg"); msg != "File is larger than this server's configured maximum upload size (0 MiB)." {
		t.Fatalf("uploads off: %v", msg)
	}

	full := newFileSite(t, nil, mib(0))
	member := full.signIn("ada@example.com")
	got := member.postFiles(400, filePart{name: "a.txt", body: []byte{}})
	if got.at("code") != "REALM_UPLOAD_QUOTA" || got.at("msg") != "Upload would exceed your organization's upload quota." {
		t.Fatalf("quota of 0: %v %v", got.at("code"), got.at("msg"))
	}

	quota := newFileSite(t, nil, mib(1))
	owner := quota.signIn("ada@example.com")
	reg := owner.zulip(200, "POST", "/register", form("event_types", "[]", "fetch_event_types", `["realm"]`))
	equal(t, "max file", reg.at("max_file_upload_size_mib"), float64(100))
	equal(t, "quota", reg.at("realm_upload_quota_mib"), float64(1))
	release := make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)
	results := make(chan upshot, 2)
	for i := range 2 {
		go func() {
			results <- owner.heldUpload(release, fmt.Sprintf("q%d.txt", i), bytes.Repeat([]byte("a"), 600*1024))
		}()
	}
	waitUntil(t, func() int {
		return quota.count("SELECT count(*) FROM files WHERE path IS NOT NULL AND created_at IS NULL")
	}, 2)
	letGo()
	var ok, refused int
	for range 2 {
		shot := waitShot(t, results)
		if shot.err != nil {
			t.Fatal(shot.err)
		}
		var ans map[string]any
		_ = json.Unmarshal(shot.body, &ans)
		switch shot.status {
		case 200:
			ok++
		case 400:
			if ans["code"] != "REALM_UPLOAD_QUOTA" {
				t.Fatalf("the other upload: %d %s", shot.status, shot.body)
			}
			refused++
		default:
			t.Fatalf("upload = %d %s", shot.status, shot.body)
		}
	}
	if ok != 1 || refused != 1 || quota.count("SELECT count(*) FROM files WHERE created_at IS NOT NULL") != 1 || quota.count("SELECT count(*) FROM files WHERE created_at IS NULL") != 0 {
		t.Fatalf("quota: %d succeeded, %d refused", ok, refused)
	}

	busy := newFileSite(t, nil, nil)
	uploader := busy.signIn("ada@example.com")
	hold := make(chan struct{})
	var holdOnce sync.Once
	drop := func() { holdOnce.Do(func() { close(hold) }) }
	t.Cleanup(drop)
	early := make(chan string, 5)
	for i := range 5 {
		go func() {
			shot := uploader.heldUpload(hold, fmt.Sprintf("w%d.txt", i), []byte("x"))
			if shot.err != nil || shot.status != 200 {
				early <- fmt.Sprintf("%d %s %v", shot.status, shot.body, shot.err)
				return
			}
			early <- ""
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case msg := <-early:
			t.Fatalf("an upload finished before the sixth: %s", msg)
		default:
		}
		if busy.count("SELECT count(*) FROM files WHERE path IS NOT NULL AND created_at IS NULL") == 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d uploads in progress", busy.count("SELECT count(*) FROM files WHERE created_at IS NULL"))
		}
		time.Sleep(5 * time.Millisecond)
	}
	started := time.Now()
	sixth := uploader.postFiles(400, filePart{name: "sixth.txt", body: []byte("no")})
	if time.Since(started) > 2*time.Second || sixth.at("msg") != "You can only upload 5 files at once." {
		t.Fatalf("sixth after %s: %v", time.Since(started), sixth.body)
	}
	// The answer comes while the refused file is still being sent.
	open, more := io.Pipe()
	t.Cleanup(func() { _ = more.Close() })
	go func() {
		_, _ = io.WriteString(more, file[:len(file)-2])
	}()
	refusal := make(chan []byte, 1)
	go func() {
		_, data, _ := uploader.postPipe(open, "multipart/form-data; boundary=x")
		refusal <- data
	}()
	select {
	case data := <-refusal:
		if !bytes.Contains(data, []byte("You can only upload 5 files at once.")) {
			t.Fatalf("the seventh: %s", data)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the refusal waited for the rest of the file")
	}
	drop()
	for range 5 {
		select {
		case msg := <-early:
			if msg != "" {
				t.Fatal(msg)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a held upload didn't finish")
		}
	}
}

func linkTo(address string) string { return "[file](" + address + ")" }

func TestFileNarrow(t *testing.T) {
	t.Parallel()
	s := newFileSite(t, nil, nil)
	ada := s.signIn("ada@example.com")
	channel := s.newChannel(ada, "Notes")
	s.putIn(channel, s.ada)
	fileURL, _ := uploaded(t, ada.postFiles(200, filePart{name: "notes.txt", kind: "text/plain", body: []byte("x")}))
	with := ada.say(channel, "files", "see "+linkTo(fileURL))
	without := ada.say(channel, "files", "no file")
	if !slices.Contains(strings.Fields(ada.find(`[["has","attachment"]]`)), with) {
		t.Fatal("has:attachment missed the message")
	}
	if slices.Contains(strings.Fields(ada.find(`[{"operator":"has","operand":"attachment","negated":true}]`)), with) {
		t.Fatal("a negated has:attachment still found the message")
	}
	if !slices.Contains(strings.Fields(ada.find(`[{"operator":"has","operand":"attachment","negated":true}]`)), without) {
		t.Fatal("a negated has:attachment missed a message without a file")
	}
}

func TestFileEvents(t *testing.T) {
	t.Parallel()
	s := newFileSite(t, nil, nil)
	ada := s.signIn("ada@example.com")
	channel := s.newChannel(ada, "Secret", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(channel, s.ada, s.mei)
	reg := ada.zulip(200, "POST", "/register", form("event_types", `["attachment"]`))
	queue, last := reg.at("queue_id").(string), number(reg.at("last_event_id"))
	const body = "hello notes\n"
	fileURL, name := uploaded(t, ada.postFiles(200, filePart{name: "notes.txt", kind: "text/plain", body: []byte(body)}))
	events, last := ada.nextEvents(queue, last)
	if len(events) != 1 {
		t.Fatalf("upload events: %v", events)
	}
	one := events[0].(map[string]any)
	equal(t, "op", one["op"], "add")
	equal(t, "type", one["type"], "attachment")
	equal(t, "space", one["upload_space_used"], float64(len(body)))
	att := one["attachment"].(map[string]any)
	equal(t, "name", att["name"], name)
	equal(t, "path", att["path_id"], strings.TrimPrefix(fileURL, "/user_uploads/"))
	equal(t, "size", att["size"], float64(len(body)))
	if ids, ok := att["message_ids"].([]any); !ok || ids == nil || len(ids) != 0 {
		t.Fatalf("message_ids %v", att["message_ids"])
	}
	if created := int64(att["create_time"].(float64)); created < time.Now().Unix()-120 || created > time.Now().Unix()+120 {
		t.Fatalf("create_time %v", att["create_time"])
	}
	msg := ada.say(channel, "notes", "see "+linkTo(fileURL))
	events, last = ada.nextEvents(queue, last)
	if len(events) != 1 || events[0].(map[string]any)["op"] != "update" {
		t.Fatalf("claim events: %v", events)
	}
	ids := events[0].(map[string]any)["attachment"].(map[string]any)["message_ids"].([]any)
	if len(ids) != 1 || number(ids[0]) != msg {
		t.Fatalf("message_ids after the claim: %v", ids)
	}
	ada.zulip(200, "DELETE", mySubscriptions, form("subscriptions", quoted("Secret")))
	listed := ada.zulip(200, "GET", "/attachments", "").at("attachments").([]any)
	if len(listed) != 1 || number(listed[0].(map[string]any)["message_ids"].([]any)[0]) != msg {
		t.Fatalf("after leaving: %v", listed)
	}
	if s.one("SELECT count(*)::text FROM events WHERE kind = 'attachment' AND $1::bigint = ANY(people)", s.mei) != "0" {
		t.Fatal("someone other than the owner was told")
	}
	id := number(att["id"])
	ada.zulip(200, "DELETE", "/attachments/"+id, "")
	events, _ = ada.nextEvents(queue, last)
	if len(events) != 1 {
		t.Fatalf("delete events: %v", events)
	}
	removed := events[0].(map[string]any)
	equal(t, "op", removed["op"], "remove")
	equal(t, "id", number(removed["attachment"].(map[string]any)["id"]), id)
	equal(t, "space", removed["upload_space_used"], float64(0))
	if list := ada.zulip(200, "GET", "/attachments", "").at("attachments").([]any); len(list) != 0 {
		t.Fatalf("list after delete: %v", list)
	}
}

type filePart struct {
	name, kind string
	body       []byte
}

func fileHeader(name string) textproto.MIMEHeader {
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "filename", "filename": name}))
	h.Set("Content-Type", "text/plain")
	return h
}

func (c *client) postFiles(status int, parts ...filePart) reply {
	c.site.t.Helper()
	return c.postFilesTo("/json/user_uploads", status, parts...)
}

func (c *client) postFilesTo(path string, status int, parts ...filePart) reply {
	c.site.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		h := fileHeader(p.name)
		if p.kind != "" {
			h.Set("Content-Type", p.kind)
		}
		part, err := w.CreatePart(h)
		if err != nil {
			c.site.t.Fatal(err)
		}
		if _, err := part.Write(p.body); err != nil {
			c.site.t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		c.site.t.Fatal(err)
	}
	return c.postRawTo(path, status, w.FormDataContentType(), buf.Bytes())
}

func (c *client) postRaw(status int, contentType string, body []byte) reply {
	c.site.t.Helper()
	return c.postRawTo("/json/user_uploads", status, contentType, body)
}

func (c *client) postRawTo(path string, status int, contentType string, body []byte) reply {
	c.site.t.Helper()
	old := c.header
	defer func() { c.header = old }()
	c.header = old.Clone()
	c.header.Set("Content-Type", contentType)
	return c.want(status, "POST", path, string(body))
}

func (c *client) postPipe(body io.Reader, contentType string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(c.site.t.Context(), http.MethodPost, c.site.url+"/json/user_uploads", body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", contentType)
	for name, values := range c.header {
		req.Header[name] = values
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	return res.StatusCode, data, err
}

type upshot struct {
	status int
	body   []byte
	err    error
}

// heldUpload sends an upload that writes its body only after release. The row
// is reserved before that, which is what the quota and the five-at-once checks count.
func (c *client) heldUpload(release <-chan struct{}, name string, body []byte) upshot {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, err := mw.CreatePart(fileHeader(name))
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		select {
		case <-release:
		case <-c.site.t.Context().Done():
			_ = pw.Close()
			return
		}
		if _, err := part.Write(body); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = mw.Close()
		_ = pw.Close()
	}()
	status, data, err := c.postPipe(pr, mw.FormDataContentType())
	return upshot{status, data, err}
}

func (c *client) open(method, path string, extra http.Header) (int, http.Header, []byte) {
	t := c.site.t
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, c.site.url+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range extra {
		req.Header[name] = values
	}
	hc := *c.http
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, res.Header, data
}

func (c *client) sees(path, body string) {
	t := c.site.t
	t.Helper()
	status, hdr, got := c.open(http.MethodGet, path, nil)
	if status != 200 || string(got) != body {
		t.Fatalf("GET %s = %d %q, want the file", path, status, got)
	}
	wantSecurity(t, hdr)
}

func (c *client) missing(path string) {
	t := c.site.t
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		status, hdr, body := c.open(method, path, nil)
		if status != http.StatusNotFound {
			t.Fatalf("%s %s = %d %q, want 404", method, path, status, body)
		}
		wantSecurity(t, hdr)
		if hdr.Get("Content-Type") != "text/html; charset=utf-8" {
			t.Errorf("%s %s type %q", method, path, hdr.Get("Content-Type"))
		}
		if method == http.MethodHead && len(body) != 0 {
			t.Fatalf("HEAD %s body %q", path, body)
		}
		if method == http.MethodGet && string(body) != notFoundPage {
			t.Fatalf("GET %s body %q", path, body)
		}
	}
}

func wantSecurity(t *testing.T, h http.Header) {
	t.Helper()
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || h.Get("Cache-Control") != "private, no-cache" {
		t.Errorf("nosniff=%q policy=%q cache=%q", h.Get("X-Content-Type-Options"), h.Get("Content-Security-Policy"), h.Get("Cache-Control"))
	}
}

func uploaded(t *testing.T, r reply) (fileURL, name string) {
	t.Helper()
	fileURL, _ = r.at("url").(string)
	name, _ = r.at("filename").(string)
	if fileURL == "" || r.at("uri") != fileURL {
		t.Fatalf("upload = %v", r.body)
	}
	return fileURL, name
}

func tempURL(t *testing.T, c *client, path string) string {
	t.Helper()
	got := c.zulip(200, "GET", path, "")
	if _, ok := got.body.(map[string]any)["filename"]; ok || got.at("msg") != "" {
		t.Fatalf("temporary address has more than the url: %v", got.body)
	}
	address, _ := got.at("url").(string)
	if !strings.HasPrefix(address, "/user_uploads/temporary/") {
		t.Fatalf("temporary address %q", address)
	}
	return address
}

func (c *client) nextEvents(queue, last string) ([]any, string) {
	t := c.site.t
	t.Helper()
	// The log is numbered after the response that saved the event. A request that
	// doesn't wait returns before that, so this one waits until the event arrives.
	r := c.zulip(200, "GET", "/events?"+form("queue_id", queue, "last_event_id", last), "")
	var out []any
	newest := last
	for _, e := range r.at("events").([]any) {
		one := e.(map[string]any)
		if one["type"] == "heartbeat" {
			continue
		}
		out = append(out, e)
		newest = number(one["id"])
	}
	if len(out) == 0 {
		t.Fatalf("no events after %s: %v", last, r.body)
	}
	return out, newest
}

func (s *site) ties(message, fileURL string) int {
	s.t.Helper()
	var n int
	if err := s.db.QueryRow(s.t.Context(), `SELECT count(*) FROM message_files mf JOIN files f ON f.id = mf.file_id
		WHERE mf.message_id = $1::bigint AND f.path = $2`, message, strings.TrimPrefix(fileURL, "/user_uploads/")).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func (s *site) counts() string {
	s.t.Helper()
	return s.one("SELECT (SELECT count(*) FROM files)::text || ' ' || (SELECT count(*) FROM file_links)::text || ' ' || (SELECT count(*) FROM events)::text")
}

func waitUntil(t *testing.T, n func() int, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got := n(); got == want {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("count is %d, want %d", got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitShot(t *testing.T, shots <-chan upshot) upshot {
	t.Helper()
	select {
	case shot := <-shots:
		return shot
	case <-time.After(10 * time.Second):
		t.Fatal("an upload didn't finish")
	}
	return upshot{}
}

// A picture has a preview, which opens for whoever may open the picture.
func TestPreviews(t *testing.T) {
	t.Parallel()
	s := newFileSite(t, nil, nil)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	noam := s.addUser("noam@example.com", "Noam Levy", auth.Member)
	outsider := s.signIn("noam@example.com")
	secret := s.newChannel(ada, "Secret", "invite_only", "true")
	s.putIn(secret, s.ada, s.mei)
	reg := ada.zulip(200, "POST", "/register", form("event_types", "[]", "fetch_event_types", `["realm"]`))
	equal(t, "formats", fmt.Sprint(reg.at("server_thumbnail_formats")), "[map[animated:false format:jpg max_height:560 max_width:840 name:840x560.jpg]]")

	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1680, 1120))); err != nil {
		t.Fatal(err)
	}
	file, _ := uploaded(t, ada.postFiles(200, filePart{name: "my plan.png", kind: "image/png", body: b.Bytes()}))
	broken, _ := uploaded(t, ada.postFiles(200, filePart{name: "broken.png", kind: "image/png", body: b.Bytes()[:200]}))
	path := strings.TrimPrefix(file, "/user_uploads")
	preview := "/user_uploads/thumbnail" + path + "/840x560.jpg"

	// Someone else can't use its address to see it, or to learn that it's a picture.
	content := func(c *client, id string) any {
		return c.zulip(200, "GET", "/messages/"+id, "").at("message").(map[string]any)["content"]
	}
	equal(t, "stolen", content(outsider, outsider.tell(noam, "[plan]("+file+")")), `<p><a href="`+file+`">plan</a></p>`)
	outsider.missing(preview)
	outsider.refused("Invalid attachment", "GET", "/thumbnail/status"+path, "")

	id := ada.zulip(200, "POST", "/messages", form("type", "channel", "to", secret, "topic", "plans", "content", "[plan]("+file+") [broken]("+broken+")")).at("id")
	equal(t, "message", content(mei, fmt.Sprint(id)), `<p><a href="`+file+`">plan</a> <a href="`+broken+`">broken</a></p>`+"\n"+
		`<div class="message_inline_image"><a href="`+file+`" title="plan"><img data-original-content-type="image/png" data-original-dimensions="1680x1120" src="`+preview+`"></a></div>`)
	status, header, data := mei.open(http.MethodGet, preview, nil)
	equal(t, "preview's status", status, 200)
	wantSecurity(t, header)
	if c, kind, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || kind != "png" || c.Width != 840 || c.Height != 560 || header.Get("Content-Type") != "image/png" {
		t.Errorf("preview %v %s %v %v", c, kind, err, header)
	}
	equal(t, "status", mei.zulip(200, "GET", "/thumbnail/status"+path, "").at("has_thumbnail"), true)
	mei.refused("Invalid attachment", "GET", "/thumbnail/status"+strings.TrimPrefix(broken, "/user_uploads"), "")
	mei.missing("/user_uploads/thumbnail" + strings.TrimPrefix(broken, "/user_uploads") + "/840x560.jpg")
	mei.missing("/user_uploads/thumbnail" + path + "/100x100.png")
	outsider.missing(preview)

	// One in a line of text opens for the readers too, and odd addresses are only links.
	inLine, _ := uploaded(t, ada.postFiles(200, filePart{name: "line.png", kind: "image/png", body: b.Bytes()}))
	mei.missing(inLine)
	ada.zulip(200, "POST", "/messages", form("type", "channel", "to", secret, "topic", "plans", "content", "Here: ![line]("+inLine+") [x](/user_uploads/1/ab/abcdefghijklmnopqrstuvwx/a%00.png) [y](/user_uploads/1/ab/abcdefghijklmnopqrstuvwx/a%FF.png)"))
	for _, at := range []string{inLine, "/user_uploads/thumbnail" + strings.TrimPrefix(inLine, "/user_uploads") + "/840x560.jpg"} {
		if status, _, _ := mei.open(http.MethodGet, at, nil); status != 200 {
			t.Errorf("%s: %d", at, status)
		}
	}
	// A browser asks again, and gets the same answer without the picture.
	if status, _, data := mei.open(http.MethodGet, preview, http.Header{"If-None-Match": {header.Get("ETag")}}); status != 304 || len(data) > 0 {
		t.Errorf("asked again: %d", status)
	}
	outsider.missing(preview)

	// It goes with the file.
	list := ada.zulip(200, "GET", "/attachments", "").at("attachments").([]any)
	ada.zulip(200, "DELETE", fmt.Sprintf("/attachments/%v", list[0].(map[string]any)["id"]), "")
	mei.missing(preview)
	equal(t, "previews left", s.count("SELECT count(*) FROM file_previews"), 1)
}

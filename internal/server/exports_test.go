package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/auth"
	"github.com/occupysaas/whisperwell/internal/exports"
	"github.com/occupysaas/whisperwell/internal/files"
)

func (s *site) makeExports() {
	s.t.Helper()
	worker := &exports.Service{Auth: &auth.Service{DB: s.db}, Files: &files.Service{DB: s.db}, URL: "https://chat.example.com"}
	if err := worker.Work(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
}

// inside returns all that an archive holds.
func inside(t *testing.T, data []byte) string {
	t.Helper()
	unzipped, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for r := tar.NewReader(unzipped); ; {
		if _, err := r.Next(); errors.Is(err, io.EOF) {
			return all.String()
		} else if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(&all, r); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExports(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	inesID := s.addUser("ines@example.com", "Ines Duarte", auth.Administrator)
	ines := s.signIn("ines@example.com")
	plan := s.newChannel(ada, "Plan")
	s.putIn(plan, s.ada, s.mei, noamID)
	mei.say(plan, "Hall", "openly said")
	mei.tell(s.ada, "said by Mei alone")
	noam.tell(s.ada, "said by Noam alone")

	const path = "/export/realm"
	// Only administrators, and only what they may export.
	for _, c := range []*client{mei, noam} {
		c.refused("Must be an organization administrator", "GET", path, "")
		c.refused("Must be an organization administrator", "GET", path+"/consents", "")
		c.refused("Must be an organization administrator", "POST", path, "")
		c.refused("Must be an organization administrator", "DELETE", path+"/1", "")
	}
	ada.refused("Exports of all public and private data are not enabled for this organization.", "POST", path, form("export_type", "full_without_consent"))
	ada.refused("Invalid export_type", "POST", path, form("export_type", "all"))
	ada.refused("Invalid data export ID", "DELETE", path+"/77", "")

	register := func(c *client) (string, string) {
		r := c.zulip(200, "POST", "/register", form("event_types", `["realm_export","realm_export_consent"]`))
		return r.at("queue_id").(string), number(r.at("last_event_id"))
	}
	queue, last := register(ines)
	noam.zulip(200, "PATCH", "/settings", form("allow_private_data_export", "true"))
	events, last := ines.nextEvents(queue, last)
	equal(t, "consent", fmt.Sprint(events[0].(map[string]any)["user_id"], events[0].(map[string]any)["consented"]), noamID+" true")
	consents := fmt.Sprint(ada.zulip(200, "GET", path+"/consents", "").at("export_consents"))
	for person, agreed := range map[string]string{s.ada: "false", s.mei: "false", noamID: "true", inesID: "false"} {
		if !strings.Contains(consents, "consented:"+agreed+" email_address_visibility:3 user_id:"+person+"]") {
			t.Errorf("consent of %s isn't %s in %s", person, agreed, consents)
		}
	}

	id := number(ada.zulip(200, "POST", path, form("export_type", "full_with_consent")).at("id"))
	ada.refused("Export still in progress", "DELETE", path+"/"+id, "")
	r := ines.zulip(200, "GET", path, "")
	equal(t, "pending", r.at("exports", 0, "pending"), true)
	equal(t, "no address yet", r.at("exports", 0, "export_url"), nil)
	ada.want(404, "GET", "/whisperwell/1/exports/"+id, "")
	equal(t, "what Ines hears", fmt.Sprint(ines.notices()), "[@_**Ada Bello|"+s.ada+"** started an export of this server’s data. It includes what people who agreed can read.]")
	equal(t, "what Mei hears", fmt.Sprint(mei.notices()), "[]")

	s.makeExports()
	events, last = ines.nextEvents(queue, last)
	if len(events) < 2 {
		more, newest := ines.nextEvents(queue, last)
		events, last = append(events, more...), newest
	}
	done := events[len(events)-1].(map[string]any)["exports"].([]any)[0].(map[string]any)
	equal(t, "finished", fmt.Sprintln(done["pending"], done["failed_timestamp"], done["deleted_timestamp"], done["export_type"], done["export_from_prior_server"]), "false <nil> <nil> full_with_consent false\n")
	ready := ada.notices()
	equal(t, "ready", ready[len(ready)-1], "Your export is ready. [Download it](https://chat.example.com/administration/export) within 7 days.")

	status, header, body := ines.open("GET", "/whisperwell/1/exports/"+id, nil)
	equal(t, "download", status, 200)
	if h := header.Get("Content-Disposition"); !strings.HasPrefix(h, "attachment") || !strings.Contains(h, ".tar.gz") {
		t.Errorf("Content-Disposition %q", h)
	}
	if h := header.Get("Cache-Control"); !strings.Contains(h, "private") && !strings.Contains(h, "no-store") {
		t.Errorf("Cache-Control %q", h)
	}
	text := inside(t, body)
	for said, there := range map[string]bool{"openly said": true, "said by Noam alone": true, "said by Mei alone": false} {
		if strings.Contains(text, said) != there {
			t.Errorf("%q in the export: %t", said, !there)
		}
	}
	mei.want(403, "GET", "/whisperwell/1/exports/"+id, "")
	if status, _, _ := s.anonymous().open("GET", "/whisperwell/1/exports/"+id, nil); status != http.StatusUnauthorized {
		t.Errorf("a stranger's download: %d", status)
	}
	// It isn't among anybody's uploads.
	equal(t, "uploads", len(ada.zulip(200, "GET", "/attachments", "").at("attachments").([]any)), 0)

	ines.zulip(200, "DELETE", path+"/"+id, "")
	ines.refused("Export already deleted", "DELETE", path+"/"+id, "")
	ada.want(404, "GET", "/whisperwell/1/exports/"+id, "")
	equal(t, "files left", s.count("SELECT count(*) FROM files WHERE name LIKE 'whisperwell-export%'"), 0)
	history := fmt.Sprint(ada.want(200, "GET", "/whisperwell/1/history?kind=exports", "").at("entries"))
	if !strings.Contains(history, "action:deleted actorId:"+inesID) || !strings.Contains(history, "action:created actorId:"+s.ada) {
		t.Errorf("history: %s", history)
	}
	equal(t, "events for members", s.count("SELECT count(*) FROM events WHERE kind LIKE 'realm_export%' AND people && ARRAY["+s.mei+"]::bigint[]"), 0)
}

func TestExportsThatEnd(t *testing.T) {
	t.Parallel()
	s, ada, _, _, _ := newPeopleSite(t)
	const path = "/export/realm"
	ask := func() string { return number(ada.zulip(200, "POST", path, "").at("id")) }

	// A server that ended in the middle doesn't try again.
	broken := ask()
	s.exec("UPDATE exports SET started_at = now()")
	s.makeExports()
	ada.refused("Export failed, nothing to delete", "DELETE", path+"/"+broken, "")
	equal(t, "told", ada.notices()[0], "Your export failed. Whoever runs this server can find the reason in its log.")

	// One that is told to stop leaves it for the next one.
	next := ask()
	during := func(what func(stop context.CancelFunc)) error {
		hold, err := s.db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = hold.Rollback(context.WithoutCancel(t.Context())) }()
		if _, err := hold.Exec(t.Context(), "LOCK TABLE linkifiers, message_history, file_links IN ACCESS EXCLUSIVE MODE"); err != nil {
			t.Fatal(err)
		}
		working, stop := context.WithCancel(t.Context())
		defer stop()
		ended := make(chan error, 1)
		go func() {
			ended <- (&exports.Service{Auth: &auth.Service{DB: s.db}, Files: &files.Service{DB: s.db}}).Work(working)
		}()
		for s.count("SELECT count(*) FROM exports WHERE started_at IS NOT NULL AND finished_at IS NULL AND failed_at IS NULL AND file_id IS NOT NULL") == 0 {
			select {
			case err := <-ended:
				t.Fatal("it ended before it began: ", err)
			case <-time.After(20 * time.Millisecond):
			}
		}
		what(stop)
		_ = hold.Rollback(t.Context())
		return <-ended
	}
	if err := during(func(stop context.CancelFunc) { stop() }); err != nil {
		t.Error(err)
	}
	equal(t, "still waits", s.one("SELECT (failed_at IS NULL AND started_at IS NULL AND file_id IS NULL)::text FROM exports WHERE export_id = $1::bigint", next), "true")
	equal(t, "files of the one that stopped", s.count("SELECT count(*) FROM files"), 0)
	// If another server took over meanwhile, this one changes nothing and says nothing.
	heard := len(ada.notices())
	taken := during(func(context.CancelFunc) {
		s.exec("UPDATE exports SET started_at = started_at + interval '1 second' WHERE export_id = $1::bigint", next)
	})
	if taken == nil {
		t.Error("a server that lost its turn went on")
	}
	equal(t, "still the other's", s.one("SELECT (failed_at IS NULL AND finished_at IS NULL)::text FROM exports WHERE export_id = $1::bigint", next), "true")
	equal(t, "said meanwhile", len(ada.notices()), heard)
	s.exec("DELETE FROM files") // as the other server does when it ends
	s.exec("UPDATE exports SET started_at = NULL WHERE export_id = $1::bigint", next)
	s.makeExports()
	equal(t, "made in the end", s.one("SELECT (finished_at IS NOT NULL AND file_id IS NOT NULL)::text FROM exports WHERE export_id = $1::bigint", next), "true")

	// The file goes after a week, and then there can be more.
	s.exec("UPDATE exports SET finished_at = finished_at - interval '8 days' WHERE export_id = $1::bigint", next)
	s.makeExports()
	ada.refused("Export already deleted", "DELETE", path+"/"+next, "")
	equal(t, "files left", s.count("SELECT count(*) FROM files"), 0)
	for range 3 {
		ask()
	}
	ada.refused("Exceeded rate limit.", "POST", path, "")
	s.exec("UPDATE exports SET requested_at = requested_at - interval '8 days'")
	s.exec("UPDATE file_space SET used = 21::bigint << 30")
	ada.refused("The export you requested is too large for automatic processing. Whoever runs this server can make it with the command: whisperwell export", "POST", path, "")
	s.exec("UPDATE file_space SET used = 0")
	s.exec("UPDATE exports SET requested_at = requested_at - interval '8 days'")
	ask()
}

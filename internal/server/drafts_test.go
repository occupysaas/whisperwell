// Adapted from Zulip: zerver/tests/test_drafts.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: HTTP tests against PostgreSQL, and our own rules.

package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/messages"
)

func TestDrafts(t *testing.T) {
	t.Parallel()
	s, ada, mei, noam, noamID := newPeopleSite(t)
	tea := s.newChannel(ada, "Tea", "invite_only", "true")
	s.putIn(tea, s.ada, s.mei)
	one := func(kind, to, topic, content string, at float64) string {
		text, err := json.Marshal(map[string]any{"type": kind, "to": json.RawMessage("[" + to + "]"), "topic": topic, "content": content, "timestamp": at})
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	save := func(c *client, drafts ...string) []any {
		t.Helper()
		return c.zulip(200, "POST", "/drafts", form("drafts", "["+strings.Join(drafts, ",")+"]")).at("ids").([]any)
	}
	list := func(c *client) []any {
		t.Helper()
		return c.zulip(200, "GET", "/drafts", "").at("drafts").([]any)
	}

	// Only the person themselves has them, the oldest first.
	ids := save(mei, one("stream", tea, "Plan", "later\n\n", 2000), one("private", noamID+","+s.mei+","+noamID, "ignored", "psst", 1000.5), one("", "", "ignored", "where?", 3000))
	equal(t, "ids", len(ids), 3)
	all := list(mei)
	equal(t, "drafts", fmt.Sprint(all), fmt.Sprintf("[map[content:psst id:%v timestamp:1000 to:[%s] topic: type:private] map[content:later id:%v timestamp:2000 to:[%s] topic:Plan type:stream] map[content:where? id:%v timestamp:3000 to:[] topic: type:]]", ids[1], noamID, ids[0], tea, ids[2]))
	equal(t, "of Ada", len(list(ada)), 0)
	first := fmt.Sprint(ids[0])
	for _, c := range []*client{ada, noam} {
		c.zulip(404, "PATCH", "/drafts/"+first, form("draft", one("", "", "", "mine", 1)))
		c.zulip(404, "DELETE", "/drafts/"+first, "")
	}

	// One that is wrong stops all of them, and a channel that someone may not
	// know of looks like a missing one.
	noam.refused("Invalid channel ID", "POST", "/drafts", form("drafts", "["+one("", "", "", "fine", 1)+","+one("stream", tea, "Plan", "x", 1)+"]"))
	noam.refused("Invalid channel ID", "POST", "/drafts", form("drafts", "["+one("stream", "999999", "Plan", "x", 1)+"]"))
	equal(t, "of Noam", len(list(noam)), 0)
	mei.refused("Timestamp is too far in the future.", "POST", "/drafts", form("drafts", "["+one("", "", "", "x", 1e300)+"]"))

	// Changing replaces all of it.
	mei.zulip(200, "PATCH", "/drafts/"+first, form("draft", one("private", s.mei, "", "to me", 4000)))
	equal(t, "changed", s.one("SELECT people::text || content || (channel_id IS NULL)::text FROM drafts WHERE draft_id = "+first), "{"+s.mei+"}to metrue")
	mei.zulip(200, "DELETE", "/drafts/"+first, "")
	mei.zulip(404, "DELETE", "/drafts/"+first, "")
	equal(t, "left", len(list(mei)), 2)

	// Two requests at once don't get past the limit.
	s.exec("INSERT INTO drafts (user_id, topic, content, edited) SELECT "+noamID+", '', 'x', n FROM generate_series(1, $1) n", messages.MostDrafts-1)
	var both sync.WaitGroup
	for range 4 {
		both.Go(func() {
			if _, err := noam.send("POST", "/json/drafts", form("drafts", "["+one("", "", "", "last", 1)+"]")); err != nil {
				t.Error(err)
			}
		})
	}
	both.Wait()
	equal(t, "at the limit", s.count("SELECT count(*) FROM drafts WHERE user_id = "+noamID), messages.MostDrafts)
	noam.refused("You can have at most 1000 drafts.", "POST", "/drafts", form("drafts", "["+one("", "", "", "x", 1)+"]"))

	// Turning it off leaves none, and nothing is saved then. Other settings don't matter.
	mei.zulip(200, "PATCH", "/settings", form("twenty_four_hour_time", "true"))
	equal(t, "after another setting", len(list(mei)), 2)
	mei.zulip(200, "PATCH", "/settings", form("enable_drafts_synchronization", "false"))
	equal(t, "after turning it off", s.count("SELECT count(*) FROM drafts WHERE user_id = "+s.mei), 0)
	const off = "User has disabled synchronizing drafts."
	mei.refused(off, "GET", "/drafts", "")
	mei.refused(off, "POST", "/drafts", form("drafts", "[]"))
	mei.refused(off, "PATCH", "/drafts/1", form("draft", one("", "", "", "x", 1)))
	mei.refused(off, "DELETE", "/drafts/1", "")
}

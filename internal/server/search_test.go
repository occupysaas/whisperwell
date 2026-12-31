package server

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/store"
)

func TestSearchMessages(t *testing.T) {
	s, ada, mei, _, _ := newPeopleSite(t)
	ch := s.newChannel(ada, "Plans", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(ch, s.ada)
	old := ada.say(ch, "old", "deployment")
	s.putIn(ch, s.mei)
	id := ada.say(ch, "Café & Tea", "[deploy](https://example.com) now")
	equal(t, "history", mei.find(`[["search","deployed"]]`), id)
	open := s.newChannel(ada, "Open")
	s.putIn(open, s.ada)
	before := ada.say(open, "early", "kickoff")
	s.putIn(open, s.mei)
	equal(t, "before they came, in the channel", mei.find(`[["channel","Open"],["search","kickoff"]]`), before)
	equal(t, "before they came, everywhere", mei.find(`[["search","kickoff"]]`), "")
	equal(t, "link", mei.find(`[["has","link"],["search","cafe"]]`), id)
	equal(t, "phrase", mei.find(`[["search","\"deploy now\""]]`), id)
	mei.zulip(200, "POST", "/user_topics", form("stream_id", ch, "topic", "Café & Tea", "visibility_policy", "3"))
	equal(t, "followed unread", mei.find(`[["is","followed"],["is","unread"],["search","deploy"]]`), id)
	first := mei.zulip(200, "GET", "/messages?"+form("anchor", "first_unread", "num_before", "1", "num_after", "1", "narrow", `[["search","deploy"]]`), "")
	equal(t, "anchor", number(first.at("anchor")), id)
	equal(t, "first", first.at("found_oldest"), true)
	equal(t, "last", first.at("found_newest"), true)
	equal(t, "excluded", mei.find(`[["search","deploy"]]`, "anchor", id, "include_anchor", "false"), "")
	direct := ada.tell(s.mei, "deploy tomorrow")
	equal(t, "direct", mei.find(`[["is","dm"],["search","deploy"],{"operator":"search","operand":"now","negated":true}]`), direct)
	mei.zulip(200, "POST", "/messages/flags/narrow", form("anchor", "oldest", "num_before", "0", "num_after", "10", "narrow", `[["search","tomorrow"]]`, "op", "add", "flag", "read"))
	equal(t, "read", mei.find(`[["is","unread"],["search","tomorrow"]]`), "")
	got := mei.zulip(200, "GET", "/messages/matches_narrow?"+form("msg_ids", "["+old+","+id+"]", "narrow", `[["search","cafe"]]`), "")
	equal(t, "topic", got.at("messages", id, "match_subject"), `<span class="highlight">Café</span> &amp; Tea`)
	equal(t, "hidden", len(got.at("messages").(object)), 1)
	mei.zulip(200, "POST", "/messages/flags/narrow", form("anchor", "oldest", "num_before", "0", "num_after", "10", "narrow", `[["search","deploy"]]`, "op", "add", "flag", "starred"))
	equal(t, "conversation", mei.find(`[{"operator":"dm","operand":[`+s.ada+`]},["search","deploy"]]`), direct)
	equal(t, "not that channel", mei.find(`[{"operator":"channel","operand":"Plans","negated":true},["search","deploy"]]`), direct)
	equal(t, "by its mark", mei.find(`[["search","#c`+ch+`"]]`), "")
	equal(t, "star", mei.find(`[["is","starred"],["search","deploy"]]`), id+" "+direct)
	ada.zulip(200, "PATCH", "/messages/"+id, form("content", "replaced @**|"+s.mei+"**"))
	equal(t, "old", mei.find(`[["search","deploy"]]`), direct)
	equal(t, "new", mei.find(`[{"operator":"mentions","operand":`+s.mei+`},["search","replaced"]]`), id)
	s.exec("DELETE FROM message_search")
	store.FillSearch(t.Context(), s.db, messages.AsHTML)
	equal(t, "filled", mei.find(`[["search","replaced"]]`), id)
	ada.zulip(200, "DELETE", "/messages/"+id, "")
	equal(t, "deleted", mei.find(`[["search","replaced"]]`), "")
}

func TestSearchAgainstPlain(t *testing.T) {
	s, a, _, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "Lists")
	s.putIn(ch, s.ada)
	// In parts, because one transaction would count the day's messages 51,000 times.
	for part := range 51 {
		s.exec(`WITH added AS (INSERT INTO messages(channel_id,sender_id,topic,content)
 SELECT $1,$2,'plans',CASE WHEN i IN (1,51000) THEN 'rare' ELSE 'word'||(i%103) END FROM generate_series($3*1000+1,$3*1000+1000) i RETURNING message_id,content)
 INSERT INTO message_search SELECT message_id,array_to_tsvector(ARRAY[content,'#c'||$1]),content,'plans',false,false FROM added`, ch, s.ada, part)
	}
	random := rand.New(rand.NewPCG(1, 2))
	for i := range 10 {
		word := fmt.Sprintf("word%d", random.IntN(103))
		order, anchor, before, after := "ASC", "oldest", "0", "17"
		if i%2 == 0 {
			order, anchor, before, after = "DESC", "newest", "17", "0"
		}
		neg := ""
		if i%3 == 0 {
			neg = "NOT "
		}
		if i < 2 {
			neg = ""
			word = "rare"
		}
		want := s.one("SELECT coalesce(string_agg(message_id::text,' ' ORDER BY message_id),'') FROM (SELECT message_id FROM messages WHERE channel_id=$1 AND "+neg+"starts_with(content,$2) ORDER BY message_id "+order+" LIMIT 17) q", ch, word)
		narrow := fmt.Sprintf(`[["channel","Lists"],{"operator":"search","operand":"%s","negated":%t}]`, word, neg != "")
		equal(t, narrow, a.find(narrow, "anchor", anchor, "num_before", before, "num_after", after), want)
	}
}

func TestSearchBackfill(t *testing.T) {
	s, a, _, _, _ := newPeopleSite(t)
	ch := s.newChannel(a, "History")
	s.putIn(ch, s.ada)
	s.exec(`INSERT INTO messages(channel_id,sender_id,topic,content,rendered_content,rendered_content_version)
 SELECT $1,$2,'old','original','<p>stale</p>',0 FROM generate_series(1,205)`, ch, s.ada)
	// Stop after the first committed batch, then resume from two servers.
	ctx, cancel := context.WithCancel(t.Context())
	count := 0
	store.FillSearch(ctx, s.db, func(text string) string {
		count++
		if count == 101 {
			cancel()
		}
		return messages.AsHTML(text)
	})
	equal(t, "checkpoint", s.one("SELECT count(*)::text FROM message_search"), "100")
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() { store.FillSearch(t.Context(), s.db, messages.AsHTML) })
	}
	workers.Wait()
	equal(t, "indexed", s.one("SELECT count(*)::text FROM message_search"), "205")
	// One that appears after others with higher numbers.
	s.exec("UPDATE search_progress SET last_id=last_id+1000")
	s.exec("INSERT INTO messages(channel_id,sender_id,topic,content) VALUES ($1,$2,'old','late')", ch, s.ada)
	store.FillSearch(t.Context(), s.db, messages.AsHTML)
	equal(t, "indexed later", s.one("SELECT count(*)::text FROM message_search"), "206")
	equal(t, "stale", a.find(`[["search","stale"]]`), "")
	equal(t, "original", len(strings.Fields(a.find(`[["search","original"]]`))), 100)
}

package server

import (
	"fmt"
	"testing"
)

func TestDeleteTopic(t *testing.T) {
	s, ada, mei, noam, noamID := newPeopleSite(t)
	ch := s.newChannel(ada, "Tea", "invite_only", "true", "history_public_to_subscribers", "false")
	s.putIn(ch, s.mei)
	path := "/streams/" + ch + "/delete_topic"
	// What Ada can't read stays, and with it what Mei set.
	mei.say(ch, "Plan", "before Ada came")
	s.putIn(ch, s.ada, noamID)
	s.exec("UPDATE channel_times SET after = (SELECT max(message_id) FROM messages) WHERE channel_id = $1::bigint AND user_id <> $2::bigint", ch, s.mei)
	mei.say(ch, "Plan", "with everyone")
	mei.say(ch, "Other", "stays")
	s.exec("DELETE FROM user_topics")
	s.exec("SELECT set_topic($1::bigint, $3::bigint, 'Plan', 1::smallint), set_topic($2::bigint, $3::bigint, 'Plan', 1::smallint)", s.mei, noamID, ch)
	equal(t, "a member", mei.zulip(400, "POST", path, form("topic_name", "Plan")).at("msg"), "Must be an organization administrator")
	equal(t, "done", ada.zulip(200, "POST", path, form("topic_name", "plan")).at("complete"), true)
	equal(t, "messages", s.one("SELECT string_agg(content, ', ' ORDER BY message_id) FROM messages WHERE channel_id = $1::bigint", ch), "before Ada came, stays")
	equal(t, "settings", s.one("SELECT string_agg(user_id::text, ' ') FROM user_topics"), fmt.Sprint(s.mei))
	equal(t, "in the history", s.count("SELECT count(*) FROM audit_entries WHERE object_type = 'messages' AND action = 'deleted'"), 1)

	// More than one batch.
	s.exec("INSERT INTO messages (sender_id, channel_id, topic, content) SELECT $1::bigint, $2::bigint, 'Long', 'x' FROM generate_series(1, 1200)", s.mei, ch)
	equal(t, "all of a long one", ada.zulip(200, "POST", path, form("topic_name", "Long")).at("complete"), true)
	equal(t, "nothing left", s.count("SELECT count(*) FROM messages WHERE topic = 'Long'"), 0)

	// What comes between two batches stays: new messages, and older ones that someone moves there.
	older := s.one("SELECT message_id FROM messages WHERE content = 'stays'")
	s.exec("INSERT INTO messages (sender_id, channel_id, topic, content) SELECT $1::bigint, $2::bigint, 'Busy', 'x' FROM generate_series(1, 600)", s.mei, ch)
	s.exec(`CREATE FUNCTION come_between() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF EXISTS (SELECT FROM old_rows WHERE topic = 'Busy') AND NOT EXISTS (SELECT FROM messages WHERE content = 'new') THEN
			UPDATE messages SET topic = 'Busy' WHERE content = 'stays';
			INSERT INTO messages (sender_id, channel_id, topic, content) SELECT sender_id, channel_id, 'Busy', 'new' FROM old_rows LIMIT 1;
		END IF;
		RETURN NULL;
	END $$`)
	s.exec("CREATE TRIGGER come_between AFTER DELETE ON messages REFERENCING OLD TABLE AS old_rows FOR EACH STATEMENT EXECUTE FUNCTION come_between()")
	equal(t, "complete", ada.zulip(200, "POST", path, form("topic_name", "Busy")).at("complete"), true)
	equal(t, "what came", s.one("SELECT string_agg(content, ', ' ORDER BY message_id) FROM messages WHERE topic = 'Busy'"), "stays, new")
	equal(t, "the same message", s.one("SELECT message_id FROM messages WHERE content = 'stays'"), older)
	s.exec("DROP TRIGGER come_between ON messages")

	// An administrator who isn't in the channel can't empty it.
	secret := s.newChannel(ada, "Secret", "invite_only", "true")
	s.putIn(secret, noamID)
	noam.say(secret, "Plan", "private")
	s.exec("UPDATE subscriptions SET active = false WHERE channel_id = $1::bigint AND user_id = $2::bigint", secret, s.ada)
	s.exec("UPDATE users SET role = 200 WHERE user_id = $1::bigint", s.mei)
	mei.zulip(400, "POST", "/streams/"+secret+"/delete_topic", form("topic_name", "Plan"))
	equal(t, "private", s.count("SELECT count(*) FROM messages WHERE content = 'private'"), 1)
}

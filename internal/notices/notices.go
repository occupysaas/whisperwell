// Adapted from Zulip: zerver/views/streams.py, zerver/actions/create_user.py and
// zerver/lib/onboarding.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go. The same bot sends the welcome, which
// names the person who wrote it. They are saved together with what they tell about.

// Package notices tells people by message what someone did that concerns them.
package notices

import (
	"cmp"
	"context"
	"errors"
	h "html"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/store"
)

// MostPeople is how many people one request writes to. If there are more, nobody
// gets a message.
const MostPeople = 100

// Person is who did something.
type Person struct {
	ID   int64
	Name string
}

func (p Person) values() map[string]string {
	return map[string]string{"actor": markup.Person(p.ID, p.Name)}
}

// Channel is one that someone was put in or taken out of.
type Channel struct {
	ID   int64
	Name string
}

// Added tells people about channels that by put them in.
func Added(ctx context.Context, tx pgx.Tx, by Person, channels map[int64][]Channel) error {
	return changed(ctx, tx, by, channels, "notice.added", "notice.addedSeveral")
}

// Removed tells people about channels that by took them out of.
func Removed(ctx context.Context, tx pgx.Tx, by Person, channels map[int64][]Channel) error {
	return changed(ctx, tx, by, channels, "notice.removed", "notice.removedSeveral")
}

func changed(ctx context.Context, tx pgx.Tx, by Person, channels map[int64][]Channel, one, several string) error {
	people := []int64{}
	for person := range channels {
		people = append(people, person)
	}
	slices.Sort(people)
	for _, person := range people {
		list := slices.SortedFunc(slices.Values(channels[person]), func(a, b Channel) int { return cmp.Compare(a.Name, b.Name) })
		err := tell(ctx, tx, person, person, func(language string) string {
			values := by.values()
			if len(list) == 1 {
				values["channel"] = markup.Channel(list[0].ID, list[0].Name)
				return mail.Phrase{Key: one, Values: values}.In(language)
			}
			text := mail.Phrase{Key: several, Values: values}.In(language) + "\n"
			for _, c := range list {
				text += "\n* " + markup.Channel(c.ID, c.Name)
			}
			return text
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Joined tells someone that a person accepted their invitation.
func Joined(ctx context.Context, tx pgx.Tx, inviter int64, who Person) error {
	return tell(ctx, tx, inviter, inviter, func(language string) string {
		return mail.Phrase{Key: "notice.joined", Values: who.values()}.In(language)
	})
}

// Welcome gives a new person what their inviter wrote. The person has no language
// yet, so it's that of the inviter, as in the email.
func Welcome(ctx context.Context, tx pgx.Tx, person int64, inviter Person, text string) error {
	return tell(ctx, tx, person, inviter.ID, func(language string) string {
		return mail.Phrase{Key: "notice.welcome", Values: inviter.values()}.In(language) + "\n" + markup.Quote(text)
	})
}

// Profile tells someone which parts of their profile a person changed.
func Profile(ctx context.Context, tx pgx.Tx, to int64, by Person, fields []string) error {
	return tell(ctx, tx, to, to, func(language string) string {
		text := mail.Phrase{Key: "notice.profile", Values: by.values()}.In(language) + "\n"
		for _, name := range fields {
			text += "\n* " + markup.Label(strings.Join(strings.Fields(name), " "))
		}
		return text
	})
}

// BotMade tells someone that there is a bot of theirs. If they didn't make it, somebody
// else is in their account.
func BotMade(ctx context.Context, tx pgx.Tx, to int64, bot Person) error {
	return tell(ctx, tx, to, to, func(language string) string {
		return mail.Phrase{Key: "notice.botMade", Values: bot.as("bot")}.In(language)
	})
}

// BotKey tells the owner of a bot that by gave it a new key.
func BotKey(ctx context.Context, tx pgx.Tx, to int64, by, bot Person) error {
	return tell(ctx, tx, to, to, func(language string) string {
		return mail.Phrase{Key: "notice.botKey", Values: both(by.values(), bot.as("bot"))}.In(language)
	})
}

// BotOwner tells someone that a bot is theirs now, and that whoever had it before may
// still know its key.
func BotOwner(ctx context.Context, tx pgx.Tx, to int64, by Person, before *Person, bot Person) error {
	if to == by.ID && before == nil {
		return nil // they know
	}
	return tell(ctx, tx, to, to, func(language string) string {
		text := ""
		if to != by.ID {
			text = mail.Phrase{Key: "notice.botOwner", Values: both(by.values(), bot.as("bot"))}.In(language) + "\n\n"
		}
		if before != nil {
			text += mail.Phrase{Key: "notice.botOldKey", Values: both(before.as("person"), bot.as("bot"))}.In(language)
		}
		return text
	})
}

// BotRefused tells the owner of a webhook bot that a channel in its address doesn't take its
// messages. channel is what the address says, and may be the name of nothing.
func BotRefused(ctx context.Context, tx pgx.Tx, to int64, bot Person, channel string) error {
	return tell(ctx, tx, to, to, func(language string) string {
		return mail.Phrase{Key: "notice.botRefused", Values: both(bot.as("bot"), map[string]string{"channel": markup.Label(strings.Join(strings.Fields(channel), " "))})}.In(language)
	})
}

// BotUnread tells the owner of a webhook bot that a request wasn't in the format of tool.
func BotUnread(ctx context.Context, tx pgx.Tx, to int64, bot Person, tool string) error {
	return tell(ctx, tx, to, to, func(language string) string {
		return mail.Phrase{Key: "notice.botUnread", Values: both(bot.as("bot"), map[string]string{"tool": tool})}.In(language)
	})
}

// BotFailed tells the owner of a bot why it got no answer from the server behind it. key is
// the text, and status what that server answered, if the text has a place for it.
func BotFailed(ctx context.Context, tx pgx.Tx, to int64, bot Person, key string, status int) error {
	return tell(ctx, tx, to, to, func(language string) string {
		return mail.Phrase{Key: key, Values: both(bot.as("bot"), map[string]string{"status": strconv.Itoa(status)})}.In(language)
	})
}

// BotAddress tells the owner of a bot that by changed where it sends what people ask it.
func BotAddress(ctx context.Context, tx pgx.Tx, to int64, by, bot Person, site string) error {
	return tell(ctx, tx, to, to, func(language string) string {
		return mail.Phrase{Key: "notice.botAddress", Values: both(both(by.values(), bot.as("bot")), map[string]string{"site": "`" + strings.ReplaceAll(site, "`", "") + "`"})}.In(language)
	})
}

func (p Person) as(name string) map[string]string {
	return map[string]string{name: markup.Person(p.ID, p.Name)}
}

func both(a, b map[string]string) map[string]string {
	maps.Copy(a, b)
	return a
}

// BotListens tells the owner of a bot that by made keys with which a program hears what the bot hears.
func BotListens(ctx context.Context, tx pgx.Tx, to int64, by, bot Person) error {
	return tell(ctx, tx, to, to, func(language string) string {
		return mail.Phrase{Key: "notice.botListens", Values: both(by.values(), bot.as("bot"))}.In(language)
	})
}

// BotDeaf tells the owner of a bot that its program doesn't take what it's told.
func BotDeaf(ctx context.Context, tx pgx.Tx, to int64, bot Person) error {
	return tell(ctx, tx, to, to, func(language string) string {
		return mail.Phrase{Key: "notice.botDeaf", Values: bot.as("bot")}.In(language)
	})
}

// Due says whether the owner of a bot may hear about a problem now: at most once an hour.
func Due(ctx context.Context, tx pgx.Tx, bot, owner int64) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO bot_warnings AS w (user_id, warned_at) SELECT user_id, clock_timestamp() FROM users WHERE user_id = $1 AND active AND bot_owner_id = $2
		ON CONFLICT (user_id) DO UPDATE SET warned_at = clock_timestamp() WHERE w.warned_at <= clock_timestamp() - interval '1 hour'`, bot, owner)
	return err == nil && tag.RowsAffected() > 0, err
}

// Export tells an administrator that by exports data, and whether private data is in it.
func Export(ctx context.Context, tx pgx.Tx, to int64, by Person, private bool) error {
	key := "notice.exportPublic"
	if private {
		key = "notice.exportConsent"
	}
	return tell(ctx, tx, to, to, func(language string) string {
		return mail.Phrase{Key: key, Values: by.values()}.In(language)
	})
}

// ExportEnded tells whoever asked for an export that it's at link, or that it failed.
func ExportEnded(ctx context.Context, tx pgx.Tx, to int64, ready bool, link string) error {
	phrase := mail.Phrase{Key: "notice.exportFailed"}
	if ready {
		phrase = mail.Phrase{Key: "notice.exportReady", Values: map[string]string{"link": link}}
	}
	return tell(ctx, tx, to, to, phrase.In)
}

// NotSent tells someone that a message of theirs wasn't sent at its time, and why.
func NotSent(ctx context.Context, tx pgx.Tx, person int64, at time.Time, why string) error {
	return tell(ctx, tx, person, person, func(language string) string {
		values := map[string]string{"time": "<time:" + at.UTC().Format(time.RFC3339) + ">"}
		return mail.Phrase{Key: "notice.notSent", Values: values}.In(language) + "\n" + markup.Quote(why)
	})
}

// Answer tells someone what became of an answer that they sent by email. key is the text.
func Answer(ctx context.Context, tx pgx.Tx, person int64, key string) error {
	return tell(ctx, tx, person, person, func(language string) string { return mail.Phrase{Key: key}.In(language) })
}

// tell sends a message from the server's bot in the language of a person, or else in
// that of another. The caller holds the lock on the administration.
func tell(ctx context.Context, tx pgx.Tx, to, other int64, text func(language string) string) error {
	var bot int64
	var language string
	if err := tx.QueryRow(ctx, `SELECT user_id, coalesce((SELECT language FROM users WHERE user_id = $1), (SELECT language FROM users WHERE user_id = $2), '')
		FROM users WHERE server_bot = 'notices'`, to, other).Scan(&bot, &language); err != nil {
		return err
	}
	body := markup.Content(strings.TrimSpace(text(language)))
	r, err := access.Render(ctx, tx, to, body)
	html := &r.HTML
	if errors.Is(err, markup.ErrLimit) {
		// It's shown as it was written. A new account must not fail because of its welcome.
		html, err = nil, nil
	}
	if err != nil {
		return err
	}
	var id int64
	err = tx.QueryRow(ctx, "INSERT INTO messages (conversation_id, sender_id, content, client, rendered_content, rendered_content_version) VALUES (conversation_of(ARRAY[$1, $2]::bigint[]), $1, $3, 'Internal', $4, $5) RETURNING message_id",
		bot, to, body, html, markup.Version).Scan(&id)
	if err == nil {
		page := h.EscapeString(body)
		if html != nil {
			page = *html
		}
		err = store.IndexMessage(ctx, tx, id, nil, page)
	}
	return err
}

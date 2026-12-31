# U3: Profiles, status and settings

Design for [U3](../../paths/u3-profiles-presence.md), issue #10.

**Status:** settled by Claude under the maintainer's standing permission (2026-12-30). The maintainer hasn't read it yet.

## Intent

People say who they are, what they're doing and how Whisperwell should behave for them. Zulip's apps find every setting that they expect.

## Personal settings

| Choice | What it means |
|---|---|
| A column for each of the 63 settings, as in Zulip | A migration for each new one, and most are only for one program |
| **One JSON column with what differs from Zulip's defaults** (chosen) | One list in Go says the name, type, allowed values and default. The database reads the few that it needs |

- `PATCH /settings` accepts every setting that Zulip documents. `user_settings` in the state has all of them, because apps expect them all. Some do nothing here yet, such as emails and sounds. **decisions.md lists those, and which item brings each.**
- Already in effect when this merges: following and unmuting topics by sending, starting or taking part; who sees an email address; showing who's online; language. The language and theme of the web app stay in the browser as well, and W4 joins them.
- `PATCH /settings` can also change the name, email address and password. They go through the same code as our own pages: the password is asked for, a new address has to be confirmed.
- **`PATCH /realm/user_settings_defaults`** (administrators) applies to people who join later, as in Zulip. It's copied when they join.
- `target_users`, with which administrators change settings of others, works for everything except what Zulip protects: privacy, email visibility, name, address and password. It's written to the history of administration.
- Each change is one event to the person: `user_settings`. Zulip no longer sends the older two kinds, so we don't either.

## Who is online

- One row a person with when they were last active and last connected. Reports come every minute, and a time is only written if the last is older than 55 seconds, as in Zulip.
- **Everyone's row has a number from one sequence**, so a program asks only for what changed since. The number is taken under a short lock, so that a later one is never visible before an earlier one.
- The rows aren't logged by the queue. The event `presence` is sent when someone comes online, in organizations of up to 100 people, as in Zulip.
- **It can be switched off for everyone**, as in Zulip, on the page for administration. Then nothing is stored or given, and stored times are deleted. Someone can also switch it off for themselves. Their times are deleted too. Zulip keeps them, which is recorded as a difference.
- A guest sees only people that they may know of. Zulip has this as an option that is off.
- The same rows aren't used for anything else, such as reports about how much someone works.

## Status

A text of up to 60 characters and an emoji, for as long as the person wants. Administrators can change it for others, as in Zulip. The event is `user_status`. The emoji uses M3's table, and M8's own emoji.

## Profile fields

All eight kinds: short and long text, choice, date, link, people, account elsewhere, pronouns. Administrators set them up, with hint, order, whether it's required, who edits it, and up to two for the summary. Text in them is formatted by M3's restricted mode. Links are only HTTP(S). An account elsewhere fills a template that an administrator wrote, and the value is encoded for an address.

## Pictures

- JPEG, PNG, GIF or WebP up to 5 MiB, made square, 100 and 500 pixels, by M8's code for pictures. Location data isn't kept.
- Its address is random and changes with the picture. It works without signing in, as in Zulip, for apps and emails.
- **No Gravatar.** It would tell another company the hash of everyone's address. Whoever has no picture gets one that the server draws: a pattern in a colour. Letters would need a font for every script, and would tell part of a name to whoever guesses the address. The web app shows the first letter itself. Apps that offer to compute Gravatar themselves get the address of ours.

## Muting someone

Their messages count as read and are hidden by the program. They still arrive, as in Zulip, and nobody is told. The rule for unread messages from M5 marks them read when they're sent.

## The web app

A page "Settings" with what works: profile, picture, status, topics that are followed by themselves, privacy, and password from A3. A card with someone's profile opens from their name. Presence is a dot with a text for screen readers. Search and notifications come with W4.

## Checks

- The list of settings is compared with the recorded state of a real Zulip: names, types, defaults and errors for each wrong kind of value.
- One table of who may see or change what: self, member, administrator, guest, deactivated, muted.
- Presence with many reports at once: no program that asks "since" misses one.
- Comparison with a real Zulip for every operation and event. Browser tests for the page, right to left and on a phone's width.

## Pull requests

1. Settings, defaults and muting.
2. Presence.
3. Profile fields and status (after M3's formatter).
4. Pictures (after M8's previews).
5. The page and the profile card.

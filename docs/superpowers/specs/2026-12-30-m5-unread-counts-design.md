# M5: unread counts and flags

Issue: [#16](https://github.com/occupysaas/whisperwell/issues/16). Brief: [m5-unread-counts.md](../../paths/m5-unread-counts.md).

**Status:** settled by Claude under the maintainer's standing permission to work on its own recommendations (2026-12-30). The maintainer hasn't read it yet.

## Intent

People see what they haven't read, the same on every device, and it's fast even after a long absence. Sending must stay as cheap as it is: it writes nothing for each recipient (M2).

Not here: reminders, notifications (N1, P3), muted people (U3), alert words and the other settings (W4), and finding mentions in the text (M3). This item stores mentions and counts them, M3 fills them in.

## How it's stored

| | For | Against |
|---|---|---|
| A row for each person and message (Zulip) | Simple. Every question is one index | A message in a channel of 10,000 writes 10,000 rows. M2 was built to avoid that |
| Only "read up to here" for each channel | Tiny | Topics are read in any order, so it would be wrong all the time |
| **Ranges of what was read, for each person and channel** (chosen) | Sending writes nothing for recipients. A range grows instead of a new row | Marking something in the middle as unread splits a range |

A range says: this person has read all messages of this channel or conversation from one number to another. Two ranges merge as soon as no unread message is between them, so there are never more of them than unread messages, plus one for each place. That is safe because M2 saves the messages of one place in the order of their numbers: none can appear later inside a range.

**Unread** is what is in none of the ranges, and only in channels that someone is in now and in their conversations.

- **Joining** marks everything before it as read. **Leaving** marks everything as read, and programs hear that. Zulip does it shortly after.
- **An account that comes back** finds what was unread before, but not what was sent meanwhile.
- **Older messages** of a channel can be marked as unread by whoever is in it, as in Zulip.
- **Everything so far** counts as read when the server is upgraded. There is no release yet, so this concerns nobody.
- **Accounts that are off:** the server notes the newest message when an account goes off. What came later counts as read when it comes back, and what was unread before still is.
- **Closed histories:** when a channel closes its history, messages that someone can't read any more become read, and programs hear that.
- **Measured with the real tables,** a million messages in 200 channels, all unread: a program starts in 0.2 s, one topic takes 2 ms, and everything takes 6 s. With every third message read, which makes 333,000 ranges, a program starts in 0.9 s, and marking 1,000 messages takes 55 ms.
- **Moved messages:** nothing can move them yet. M6 has to carry over who hasn't read a message, because in its new channel its old number can be inside a range.
- Changes to one person's ranges wait for each other. The lock comes after those for the administration and the channel.

### Measured

3 million messages in 200 channels, on the development computer, with other work running:

| | |
|---|---|
| A million unread, counted | 100 ms |
| The newest 50,000 of them with their topics, as for `unread_msgs` | 150 ms |
| 999 unread ones scattered over a million old messages | 30 ms with topics |
| Someone who read one topic of three for years: 640,000 ranges | 320 ms to 1.1 s |
| Marking more as read, where the last range grows | about 2 ms |

`unread_msgs` has at most 50,000, as in Zulip, and `old_unreads_missing` says so. The question looks at a window of the newest numbers first and makes it larger until it has enough.

## Other flags

Few messages have them, so they are rows for one person and message: `starred`, `collapsed`, and the kinds of mention. Someone who can't read a message any more doesn't get its flags either. `historical` still follows from when someone was in the channel.

## Operations

| | |
|---|---|
| `POST /messages/flags` and `/messages/flags/narrow` | As Zulip, with its limit of 5,000 for a filter. A message that someone may not read answers like one that isn't there |
| `POST /mark_all_as_read`, `/mark_stream_as_read`, `/mark_topic_as_read` | As Zulip. Marking all is one short change here, so `complete` is always true |
| `GET /messages/{id}/read_receipts` | Those who got the message, are still there and have read it, but not its sender. People can't turn that off for themselves until W4 |
| `POST /user_topics` and `PATCH /users/me/subscriptions/muted_topics` | Mute, unmute, follow |
| `POST /messages` | `read_by_sender`, and `automatic_new_visibility_policy` if a topic is followed because of it |
| `GET /messages` | The anchor `first_unread`. The filters `is:unread`, `is:starred`, `is:followed`, `is:muted`, `in:home` and `in:all`. `is:mentioned` comes with M3, which finds mentions |

`is:unread` and `first_unread` choose the gaps between ranges, and don't go through what was read.

## Events and state

- **`update_message_flags`**, only to the person concerned, with the numbers of the messages. More than 5,000 are several events. For `unread` it has the details that programs need for their counts, read with the rights of that moment.
- **A message's own event** has the flags of the moment when it was sent. What changed since follows as events, so counts are right after a break too.
- **`user_topic`** and the older `muted_topics`.
- **`POST /register`** answers `unread_msgs`, `starred_messages`, `user_topics`, `muted_topics`, `recent_private_conversations` and `realm_enable_read_receipts`.

## Following topics

Whoever starts a topic follows it, and whoever writes in a topic of a channel that they muted unmutes it there. Those are Zulip's defaults for people. Changing them comes with W4.

- **One row for each topic that someone set,** without regard to upper and lower case. Events carry what was set, so several changes arrive in their order.
- **The messages of a channel are saved one after the other,** so of several people who start a topic at the same moment, only one follows it.
- **Someone who can't read a topic's older messages** starts it as far as they know. Otherwise the answer would tell them that the topic exists.
- **`is:followed`** looks up the followed topics, and doesn't go through whole channels.
- **Measured** with a million unread messages, half of the channels muted and 5,000 topics set: the newest messages take 20 ms, the list from the first unread one 0.8 s, followed topics 60 ms, and everything that isn't muted 0.3 s.

## Testing

- **Random changes** (sending, reading, marking as unread, joining, leaving, accounts off and on) against a plain list with one entry for each person and message. After each step the unread messages, the filters and `first_unread` have to agree, no two ranges overlap, and none that could merge are apart.
- **Several programs of one person**, some with a break, have to end with the same counts as a new one. This joins the random test of M4.
- **At the same moment:** two devices that read, sending and reading, leaving and reading.
- A guest, and someone who lost access, for each operation and filter.
- **Against a real Zulip:** flags, filters, counts, topics, and the events for them. The `read` flag is compared again.
- **Speed**, by hand, with the table above and the real schema.

## Build order

1. Ranges, the operations for flags, `unread_msgs`, filters, events, receipts.
2. Topics that are muted or followed, and recent conversations.

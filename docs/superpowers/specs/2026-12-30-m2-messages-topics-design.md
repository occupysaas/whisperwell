# M2: Messages and topics

Design for [M2](../../paths/m2-messages-topics.md), issue [#13](https://github.com/occupysaas/whisperwell/issues/13).
The maintainer asked for work to go on with the recommended choices on 2026-12-30. The last section lists the ones to look at.

## Intent

People write to a channel and topic or directly to each other, and read it back in order. Programs written for Zulip do the same without a change. Live updates (M4), unread
counts (M5), formatting (M3), editing (M6) and search (M7) all build on what is stored here.

## Scope

| Operation | |
|---|---|
| `POST /messages` | To a channel by name or number, or to people by numbers or addresses |
| `GET /messages` | Around an anchor, or by number, with the filters below |
| `GET /messages/{message_id}` | One message |
| `GET /users/me/{stream_id}/topics` | The topics of a channel, newest first |

Also the fields that waited for messages: `first_message_id`, `stream_weekly_traffic`, `is_recently_active` and `max_message_id`.

**Filters:** `channel`, `topic`, `dm`, `dm-including`, `sender`, `id`, `near` (does nothing, as in Zulip), `with`, `channels:public`, `is:dm` and `is:resolved`, with their older names, and negated where Zulip allows it.
The others (`has`, `search`, `mentions`, `in`, the rest of `is`) need flags, formatting or an index. They answer that they aren't supported yet, never with a wrong list. They come with M5, M7 and M8.

**Not here:** a page to read and write is W1 and W2.

## How messages are stored for years

| | | Trade-off |
|---|---|---|
| **1. One table** (chosen) | Text in the same row. PostgreSQL moves long ones out by itself | The table grows. Every question goes through an index that starts with the channel or conversation, so its speed follows what is asked for and not the whole |
| 2. One part for each year | Old parts could go to slower disks | A channel's messages would be in all parts, so each question looks in each. Zulip has one table with hundreds of millions of rows |
| 3. Text in a table of its own | The list is smaller | Every page needs both |

If a server ever outgrows that, the table can be split by number later without a change to the API. The trial is repeated with text and topics before the pull request.

## Storing

- `messages` gets `topic` (null for direct ones), `content` and `client`. A topic is the same whatever its capitals. Each message keeps its own spelling, and a list of topics shows that of the newest message *that the reader may read*.
- **In one channel or conversation, messages become readable in the order of their numbers.** A1's lock for sharing doesn't give that: the one with 101 could be saved before the one with 100, and someone who
  had read up to 101 would miss 100. So the trigger also takes a lock of that channel or conversation until the message is saved. Sending waits only for sending in the same place. The time of sending is set after
  that lock too. A transaction that sends to several places does so in a fixed order.
- **Across channels** two messages that are sent at the same moment can become readable in the other order. A program that only asks "after number N" could miss the smaller one. Zulip has the same, and its programs
  ask by event queue for that. M4 gives events their own order.
- **Formatting is M3's.** Until then `content` as HTML is the text itself, escaped, with paragraphs and line breaks. Only the text is stored, so M3 changes nothing that is saved.

## Sending

In one transaction: lock the channel for sharing, look at the channel and the sender *after* that, decide, store.

**To a channel,** in Zulip's order and with its messages:

1. The channel is there. For someone who doesn't know of it, "Channel 'x' does not exist" says the same whether it's private or missing.
2. `can_send_message_group`, for bots also through their owner.
3. Not archived.
4. Public and not a guest, or in it, or a bot whose owner is in it, or the history is shared and they may open it.
5. A new topic needs `can_create_topic_group`, for bots also through their owner. Whether it's new is answered from what the sender may read. Channels with protected history let everyone start topics, in Zulip and here, so this is only a second lock on that door.
6. The rule for the empty topic. `(no topic)` and `general chat` mean the empty one, as in Zulip, and are changed to it before 5. A channel that says "inherit" allows it, until W4 has the setting for all channels.

**To people:** all active, up to 100 at once, by number or by the address that the sender sees. An address that is hidden from them answers like one that nobody has. The sender is always one of them, and alone it's a note to oneself. Two new permissions, both for everyone as in Zulip:

| Permission | |
|---|---|
| `direct_message_permission_group` | At least one account in the conversation has it, the sender and bots included |
| `direct_message_initiator_group` | Who may start a conversation that has no messages yet |

Neither is asked when a bot sends, or when all others are bots, or for a note to oneself.

- **Text:** empty and null bytes are refused, more than 10,000 characters are cut, as in Zulip. A topic has at most 60.
- **Nobody writes in someone else's name.** `sender` and `forged` are refused. Imports (I1) go another way.
- The answer has the number and the address of the message. The address of one in a channel has its name only for someone who knows of the channel.
- `queue_id` and `local_id` are accepted and do nothing until M4. `read_by_sender` waits for M5. All three are named in `ignored_parameters_unsupported`.

## Reading

Every list joins A1's rule and nothing else decides. Two lists of ranges:

- **With a filter for one channel** (or `channels:public`, unless they're a guest): all that someone may read there. A negated filter never opens this list.
- **Otherwise:** what they *received*: what arrived while they were in the channel, and their conversations. That is Zulip's combined feed. A new function `received(person)` beside `readable` answers it from the same table,
  and never gives more than `readable`. A test compares them.

Filters for channels and people choose ranges. Those for topic, sender and number, and the anchor, go inside each range *before* the newest or oldest is taken, or matches would be lost. Then as in A1's trial:
the first match of each range, the N ranges with the nearest, N from each, sorted. Moved messages go through their own index.

| Filter | Index |
|---|---|
| Channel and topic | channel, topic in small letters, number |
| Sender | sender, channel, number |
| Negated ones | None. They go through the range, which is slow only if nearly everything is left out |

**`with`** is replaced before anything else. If the asker may read the message, its channel and topic, or its people, take the place of the ones asked for. If not, or if there is none, what they asked for stays, and without that it's refused, both with the same words.

- Order, anchors, limits (5,000 at once), `found_oldest`, `found_newest` and `found_anchor` are Zulip's. `first_unread` is the newest, until M5. `date` is by the time of sending.
- One transaction with one view of the database for the whole answer, so nobody gets the new text of a message that they could only read before.
- A filter that names a channel or person that the asker doesn't know of answers as if there were none.
- `allow_empty_topic_name` works on all three operations. Without it the empty topic is called `general chat`, for older programs.
- `flags` is `["read"]` until M5, with `historical` for what someone didn't receive. `reactions`, `submessages` and `topic_links` are empty until M8, never, and M3.
- **Guests** see the names of senders in what they read, as everywhere.

**Topics:** for each topic in the index, a jump to its newest message in each range, and then to the next topic. That isn't bound by the number of messages, except where a topic has many moved ones. Someone with many ranges makes several jumps for each topic. Each has the number of its newest message *that the person may read*, and topics without one are left out.

## Mistakes in Zulip that this must not have

| Notice | Here |
|---|---|
| GHSA-42mq-rxcr-wj72: a forged sender in a direct message to several people | No request can name a sender |
| GHSA-5r8f-gq2h-fcgp: guests read channels that they aren't in | Every read path has a test with a guest |
| GHSA-4r83-8f94-hrph: script in a topic | A topic is text everywhere. The answer never has it as HTML |

## Notices (part 2)

Zulip tells people by message when they're added to or taken out of a channel, when a channel is made, and when someone joins by their invitation. M1 and U1 promised these for now.

- They come from a bot of the server, "Notification Bot", which is made with the database. It can't sign in, be changed, or be put in a channel or group, and it isn't in lists of people. People can answer it.
- People hear about channels that existed before the request, from someone else, and only if a request concerns at most 100 of them. Bots hear nothing.
- Texts are in the reader's language, in all 31. They're saved as text, so they stay in the language of that day.
- `welcome_message_custom_text` goes to whoever joins, from the same bot, as a quotation of the administrator who wrote it. Someone new has no language yet, so it's that of the inviter, as in the email.
- They're saved in the same transaction as what they tell about, so there is never one without the other.
- **Corrected while building:** Zulip writes about a new channel only in organizations that turned that on or chose a channel for it. These settings come with W4, and the messages with them.

## Testing

- Each rule of sending, for a member, guest, administrator, bot and someone who isn't in the channel. The refusals for a private channel and a missing one are compared letter by letter.
- A table of read paths with someone who isn't allowed: each operation and each filter, also negated, by number, with an anchor in the middle, and the two fields of channels.
- Random questions (filters, anchors, amounts) against a plain list that applies Zulip's rules to all messages.
- Sending while the channel is archived, made private or left.
- **Against a real Zulip:** sending and its refusals, ranges and anchors, filters, topics, and A1's rule for private channels in both kinds of history.
- **Speed**, by hand: 5 million messages with text. A page of a channel, topic, conversation, the combined feed and the topics of a channel with 10,000 of them, each under 50 ms. Then the bad cases: a sender who wrote much elsewhere and little here, a sender with nothing, a negated filter, an old anchor, and topics hidden by a gap. Their times are written down with the plans.

## Build order

1. **Messages:** storing, the four operations, permissions with their texts, the comparison, tests.
2. **Notices**, which closes the issue.

## Decisions for the maintainer

1. One table for all years.
2. Filters that need later items are refused until then.

## Sources

Zulip at the pinned commit: `zerver/views/{message_send,message_fetch,streams}.py`, `zerver/actions/message_send.py`, `zerver/lib/{addressee,recipient_users,message,message_cache,narrow,topic,streams,url_encoding}.py`. Nothing else.

## Review

Codex found eleven problems in the first version on 2026-12-30. Ten are answered above. One stays: a new account's combined feed is empty at first, while Zulip puts some older messages there. A1 decided that, and they can be read in their channels.

## Measured

On 2026-12-30, on the maintainer's computer, through the API: 5 million messages with text (2.7 GB with indexes), 5,000 people, 2,000 channels, and someone in 400 channels and 300 conversations. Best of three after a first try.

| List of 100, unless it says otherwise | |
|---|---|
| Combined feed: newest, in the middle, oldest, by date | 9–15 ms |
| Combined feed, 1,000 | 45 ms |
| A channel, topic or conversation, also around an old message | 2–7 ms |
| By sender: many, few or none | 4–12 ms |
| Resolved topics, when there are none | 4–7 ms. Without an index of their own it took 2 to 18 seconds |
| Everything except a channel, sender or topic | 8–17 ms |
| Topics of a channel: 5, and 7 beside one with hundreds of thousands of hidden messages | 2–4 ms |
| Topics of a channel with 10,000 | **250 ms, five times the aim.** Few channels have so many, and the web app can show the newest first when W1 is built |
| All 1,468 channels | 200 ms, of which about 30 ms are new. Most is counting people, from M1 |
| Sending, from 20 programs | About 2,200 a second to 20 channels, and 290 to one. **Corrected:** this first said 2,200 for one channel too, from a test database that didn't wait for the disk. Messages of one channel are saved one after the other, so there each waits for the disk |

A negated filter that leaves out nearly everything still reads the whole range. That wasn't measured.

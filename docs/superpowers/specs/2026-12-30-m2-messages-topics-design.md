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

**Filters:** `channel`, `topic`, `dm`, `dm-including`, `sender`, `id`, `near`, `with` and `channels:public`, with their older names, and each of them negated where Zulip allows it.
These find a conversation. The others (`is`, `has`, `search`, `mentions`, `in`) need flags, formatting or an index. They answer that they aren't supported yet, never with a wrong list. They come with M5, M7 and M8.

**Not here:** a page to read and write is W1 and W2.

## How messages are stored for years

| | | Trade-off |
|---|---|---|
| **1. One table** (chosen) | Text in the same row. PostgreSQL moves long ones out by itself | The table grows. Every question goes through an index that starts with the channel or conversation, so its speed follows what is asked for and not the whole |
| 2. One part for each year | Old parts could go to slower disks | A channel's messages would be in all parts, so each question looks in each. Zulip has one table with hundreds of millions of rows |
| 3. Text in a table of its own | The list is smaller | Every page needs both |

If a server ever outgrows that, the table can be split by number later without a change to the API. The trial is repeated with text and topics before the pull request.

## Storing

- `messages` gets `topic` (null for direct ones), `content` and `client`. A topic is the same whatever its capitals, and shows the ones of its newest message.
- Numbers come from A1's trigger, so they rise in the order in which messages came to their channel, and every message has a greater one than those that were already readable there.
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
5. A new topic needs `can_create_topic_group`. Whether a topic is new is only answered from what the sender may read. Otherwise the refusal would tell whether a topic exists.
6. The rule for the empty topic. A channel that says "inherit" allows it, until W4 has the setting for all channels.

**To people:** all active, up to 100 at once. The sender is always one of them, and alone it's a note to oneself. Two new permissions, both for everyone as in Zulip:

| Permission | |
|---|---|
| `direct_message_permission_group` | At least one person in the conversation has it. Bots don't count for either |
| `direct_message_initiator_group` | Who may start a conversation that has no messages yet |

- **Text:** empty and null bytes are refused, more than 10,000 characters are cut, as in Zulip. A topic has at most 60.
- **Nobody writes in someone else's name.** `sender` and `forged` are refused. Imports (I1) go another way.
- The answer has the number and the address of the message. The address of one in a channel has its name only for someone who knows of the channel.
- `queue_id` and `local_id` are accepted and do nothing until M4. `read_by_sender` waits for M5. All three are named in `ignored_parameters_unsupported`.

## Reading

Every list joins A1's rule and nothing else decides. Two lists of ranges:

- **With a channel** (or `channels:public`): all that someone may read there.
- **Without one:** what they *received*: what arrived while they were in the channel, and their conversations. That is Zulip's combined feed. A new function `received(person)` beside `readable` answers it from the same table,
  and never gives more than `readable`. A test compares them.

The query takes the newest or oldest of each range first, as in A1's trial. A filter on topic goes by an index of its own. `sender` alone goes through an index on the sender.

- Order, anchors, limits (5,000 at once), `found_oldest`, `found_newest` and `found_anchor` are Zulip's. `first_unread` is the newest, until M5. `date` is by the time of sending.
- One transaction with one view of the database for the whole answer, so nobody gets the new text of a message that they could only read before.
- A filter that names a channel or person that the asker doesn't know of answers as if there were none.
- `flags` is `["read"]` until M5, with `historical` for what someone didn't receive. `reactions`, `submessages` and `topic_links` are empty until M8, never, and M3.
- **Guests** see the names of senders in what they read, as everywhere.

**Topics:** one step through the index for each topic, not through every message. Each has the number of its newest message *that the person may read*, and topics without one are left out.

## Mistakes in Zulip that this must not have

| Notice | Here |
|---|---|
| GHSA-42mq-rxcr-wj72: a forged sender in a direct message to several people | No request can name a sender |
| GHSA-5r8f-gq2h-fcgp: guests read channels that they aren't in | Every read path has a test with a guest |
| GHSA-4r83-8f94-hrph: script in a topic | A topic is text everywhere. The answer never has it as HTML |

## Notices (part 2)

Zulip tells people by message when they're added to or taken out of a channel, when a channel is made, and when someone joins by their invitation. M1 and U1 promised these for now.
They come from a bot of the server, "Notification Bot", which is made with the database, can't sign in and isn't counted as a person. Texts are in the reader's language, in all 31.
`welcome_message_custom_text` goes to whoever joins, from the same bot.

## Testing

- Each rule of sending, for a member, guest, administrator, bot and someone who isn't in the channel. The refusals for a private channel and a missing one are compared letter by letter.
- A table of read paths with someone who isn't allowed: each operation and each filter, also negated, by number, with an anchor in the middle, and the two fields of channels.
- Random questions (filters, anchors, amounts) against a plain list that applies Zulip's rules to all messages.
- Sending while the channel is archived, made private or left.
- **Against a real Zulip:** sending and its refusals, ranges and anchors, filters, topics, and A1's rule for private channels in both kinds of history.
- **Speed**, by hand: 5 million messages with text. A page of a channel, topic, conversation, the combined feed and the topics of a channel with 10,000 of them, each under 50 ms.

## Build order

1. **Messages:** storing, the four operations, permissions with their texts, the comparison, tests.
2. **Notices**, which closes the issue.

## Decisions for the maintainer

1. One table for all years.
2. Whether a topic is new is told only as far as someone may read. Zulip lets someone find out that a topic exists before they joined.
3. Filters that need later items are refused until then.

## Sources

Zulip at the pinned commit: `zerver/views/{message_send,message_fetch,streams}.py`, `zerver/actions/message_send.py`, `zerver/lib/{addressee,recipient_users,message,message_cache,narrow,topic,streams,url_encoding}.py`. Nothing else.

# W3: sidebar, inbox and recent conversations

Issue: [#24](https://github.com/occupysaas/whisperwell/issues/24). Brief: [w3-sidebar-inbox.md](../../paths/w3-sidebar-inbox.md).

**Status:** settled by Claude under the maintainer's standing permission to work on its own recommendations (2026-12-30). The maintainer hasn't read it yet.

## Intent

People see at a glance what is new and for whom, get there with one click, and get to any other conversation by typing a few letters.

Not here: writing (W2), search in messages and channel settings (W4), pictures and who is online (U3), moving by keyboard through lists (W5), counts of mentions (M3), and layouts of one's own.

## The first page: the inbox

| | For | Against |
|---|---|---|
| **Inbox: everything unread, by conversation** (chosen, as Zulip) | Answers "what do I have to read?", and gets empty | Empty for someone who has read everything |
| Recent conversations | Never empty | Mixes read and unread, and grows without end |
| All messages in one list | Nothing is missed | Too much in a busy team |

When it's empty it says so, and the sidebar is there for the rest. Direct messages come first, then channels by name with pinned ones on top, and in each the topics with the newest unread message first. Each row leads to the first unread message there, and has a button that marks it as read. Muted channels and topics aren't shown, unless a topic was unmuted or is followed.

## Sidebar

- **Inbox**, with the number of everything unread that isn't muted.
- **Direct messages:** the eight newest conversations, and any others with unread messages. "Show all" opens the rest.
- **Channels:** pinned first, then by name, and muted ones last and paler. The number is what isn't muted.
- **Topics** of the channel that is open: the six newest, up to ten if older ones have unread messages, and always the open one. These are Zulip's rules. "Show all topics" opens the rest. Muted ones are only there.
- On a phone the same list is behind the menu button.

Numbers over 999 are shown as `999+`. Zulip sends the newest 50,000 unread messages at the start. If there are more, the total gets a `+`.

## Quick switching

`Ctrl+K` (`⌘K` on a Mac), or the button above the list, opens a dialog with one field. It finds channels, topics that this tab knows, and people. Each word has to begin a word of the name. What starts with the text comes first, then what was used last. Enter opens it.

## Topics: follow and mute

The bar above a topic has a menu: follow, mute, or as usual. It uses the operations of M5. There is no other item for it.

## How counts stay right

`web/src/live/unread.ts` holds the number of each unread message with its place, from the state at the start. New messages, `update_message_flags` and changes of subscriptions keep it right. When the message view marks something as read, the event changes the counts a moment later. Counts for each topic and channel are kept beside it, so that 50,000 unread messages cost nothing when one arrives.

Topics come from `GET /users/me/{stream_id}/topics` when a channel opens, and new messages move them up.

## Tests

- **Without a browser:** counts after each kind of event, compared with counting a plain list after thousands of random events; which topics are shown; the order of the inbox; finding by words, also in Hebrew and with accents.
- **In a real browser against the real server:** something unread appears in the inbox and the sidebar, goes away after reading, also in a second tab; muting takes it out; the switcher finds a channel, a topic and a person; no direct messages; right to left, a phone's width, and the accessibility check.

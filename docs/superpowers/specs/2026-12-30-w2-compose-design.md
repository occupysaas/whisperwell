# W2: Writing messages

Item: [W2](../../paths/w2-compose.md). Settled by Claude on the maintainer's standing instruction, not read by them yet.

## Why now

The maintainer wants a version that people can run and give suggestions on. Without writing there is little to try.

## What people see

- **A box at the bottom of every view.** In a topic or a direct conversation it writes there. In a whole channel it has a field for the topic, with
  the topics of the channel to choose from. A new name starts a topic. The channel's rule on messages without a topic applies.
- **New message** in the sidebar opens a dialog to choose a channel and topic, or people. It leads to that view with the box focused. Also for a conversation that has no messages yet.
- The box grows with the text, up to 40% of the window, and never covers the last message. On a phone's width everything stays reachable.
- **Enter sends, Shift+Enter starts a line.** It is Zulip's setting `enter_sends`, with a switch beside the box ("Enter sends"). With it off, Ctrl+Enter or
  Cmd+Enter sends. New accounts have it on, unlike Zulip, because most chat apps do so. Accounts that chose keep their choice. On a touch screen Enter always
  starts a line. Enter never sends while an input method composes or a list of suggestions is open, and starts a line inside an open code block.
- **Preview** shows what the server makes of the text (`POST /messages/render`), through the same component as messages.
- **Suggestions** while typing: `@` people, groups, `all` and `topic`; `#` channels, then `>` topics; `:` emoji after two letters. Arrows, Enter or Tab, Escape. People who
  share a name get `@**Name|id**`. A name that breaks the syntax is written so that the server understands it.
- **Buttons** for bold, italic, link, list, quote, code, emoji and files, with Ctrl/Cmd+B, I and Shift+L. They wrap or unwrap what is selected, and undo works.
- **Files** by button, paste and drop. Each shows its name, progress and a button to stop. Sending waits for them. What is ready becomes a link in the text. Too large, no space left and refused each have their own text.
- **Quote and reply** and **Copy link** in a menu on each message. Quoting uses the message's source (`apply_markdown=false`), a fence longer than any in it, and a silent mention.

## What must not go wrong

- **Text is never lost.** Drafts stay in this browser for each account and place, up to 100 for 30 days, saved while typing and when the page closes. Signing out on purpose
  deletes them, as someone else may use the browser next. A session that ends by itself leaves them. Two tabs don't overwrite each other: the newest text counts.
- **Never sent twice.** One request for each send. The box empties at once and the message shows as "Sending". It is replaced by the real one, by the answer or by the event, whichever comes
  first (`local_id` and `queue_id`). If the server refuses, the text comes back with the reason. If the connection fails, nobody knows whether it arrived: it says so, looks for it after reconnecting,
  and offers **Send again** only as a choice.
- Messages appear in the order of the server. After sending, the view goes to the end, and jumps to the newest first if older ones were open.
- Going to another view doesn't stop a send or an upload, and what it makes goes to where it began.
- Someone who may not write here sees why in place of the box: not in the channel (with a button to join, if they may), the channel is archived, or its rules.
- All of it works by keyboard, with names for screen readers, and in all languages and both directions.

## Out of scope

A visual editor, typing notices (W5), editing (M6), drafts on the server and sending later (M10).

## Emoji

The names come from the table the formatter has. The server gives them as one file that browsers keep, with the version in its address, and own emoji come from the state. The picker has a search field and recent ones.

## Pull requests

1. Writing: box, sending, drafts, preview, suggestions, files, buttons, new message, quoting.
2. Reactions below messages: who reacted, adding and removing, the same picker. It also shows own emoji.

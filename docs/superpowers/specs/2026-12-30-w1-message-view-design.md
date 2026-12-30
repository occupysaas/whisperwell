# W1: reading messages

Issue: [#22](https://github.com/occupysaas/whisperwell/issues/22). Brief: [w1-message-view.md](../../paths/w1-message-view.md).

**Status:** settled by Claude under the maintainer's standing permission to work on its own recommendations (2026-12-30). The maintainer hasn't read it yet.

## Intent

People open a channel, a topic or a direct conversation, start where they stopped reading, and scroll through years of messages without the page jumping. What others write appears by itself, and never moves what someone is reading.

Not here: writing (W2), counts, topics and direct messages in the sidebar, an inbox (W3), pictures of people (U3), formatting beyond what the server sends (M3), reactions (M8), and moving through messages by keyboard (W5).

## What we keep from Zulip, and what we change

| | Zulip | Here |
|---|---|---|
| Channels, topics and conversations as separate views | Yes | The same |
| Start at the first unread message | Yes | The same, with a line above it |
| One name above several messages of a person on the same day | Yes | The same, but the name is repeated every ten minutes by the clock, so that times are easy to see |
| A bar with channel and topic, where the topic changes | Yes | The same. It stays at the top while scrolling |
| A blue box marks one message, and moves while scrolling | Yes | No box. W5 decides how the keyboard chooses a message |
| Messages count as read when the box passes them | Yes | They count when their end was on the screen, while the window is in use |
| Addresses | `#narrow/channel/12-lobby/topic/Plan` | `/channel/12-lobby?topic=Plan`. Zulip's addresses lead there, so old links work |
| History kept in the browser | Up to 25,000 messages, loaded at the start | Only what is near the reader. The server answers in milliseconds |

## Ways to scroll through long histories

| | For | Against |
|---|---|---|
| Keep everything that was loaded in the page | Simple | Slow after a few thousand messages |
| A virtual list that guesses heights | Any length | Messages differ in height, so guesses are wrong and the page jumps. Finding text with the browser and screen readers suffer |
| **A window onto the history** (chosen) | At most 400 messages in the page. Heights are always real | What was dropped is asked for again when someone scrolls back |

Scrolling near an end loads 100 more there, and drops as many at the other end once there are more than 400. The scrollbar shows the place in the window, not in the whole history, as in Zulip.

**Keeping the place.** The view remembers the first message that begins on the screen and how far it is from the top. Whenever anything changes the height (messages added or dropped, a picture that loads, a narrower window), it puts that message back before the browser paints. Browsers can do part of this themselves, but Safari can't, so that is turned off and there is one way for all.

**New messages** at the end follow one rule: if the end was on the screen, scroll to the new end, but never so far that the first unread message leaves the top. So somebody who comes back to a window finds what they missed, and not only the end. Otherwise the place stays, and a button says how many new messages are below.

## Marking as read

A message counts as read when its end was on the screen, or was passed while scrolling down, while the page is visible and has the focus. Jumping to the end passes nothing. Numbers are sent together, at most once a second, and again after a failure. In a topic opened by a link to one message, nothing changes: what was on the screen was read.

## Staying up to date

One event queue for each tab, for the whole app (`web/src/live`). It starts after signing in with the state that is needed now, and other items add theirs. Events are applied in order. If the queue is gone, or the computer slept, it starts again: the state is replaced, and the open view asks for what it missed while keeping its place. Waits grow after failures up to a minute, with some chance in them, and a line says that there is no connection.

A tab shows one view at a time, which holds its messages. It decides whether a new message belongs to it, and events change its messages.

## Safety

Message content is HTML from our server, which M3 has to make safe. Only one component puts it into the page. The security policy that the server already sends doesn't allow scripts in it either. Names, topics and channels are always text.

## Addresses

- `/channel/12-lobby`, `/channel/12-lobby?topic=Plan` and `/direct/3,5`, each optionally with `near=123`. The name after the number is only for people. Topics aren't in the path, because browsers change paths with `.`, `..` or nothing between slashes, and topics can be all of these.
- `/#narrow/…` in Zulip's forms for these leads to them. Others say that the page doesn't exist until W4 has filters.
- Someone who may not read a channel sees the same as if it didn't exist.

## Sidebar until W3

The names of the channels that someone is in, as links. Without them nobody could open one.

## Tests

- **Without a browser:** grouping, days and lines; the window (adding, dropping, both ends); which messages belong to a view; the event queue with failures, a lost queue and repeated events; addresses.
- **In a real browser against the real server,** with a few thousand messages: starts at the first unread; scrolling up and down through all of it finds each message once and in order; the message on the screen doesn't move by more than a pixel when older ones load, new ones arrive or the window changes; marking as read on the screen only; right to left; and the accessibility check.
- **Speed** is measured by hand, as tests that measure time fail by chance. On the development computer a conversation opens in 0.12 s, and scrolling through 1,200 messages keeps 60 frames a second. With the processor slowed down six times it's 0.7 s, and frames take up to 0.27 s while older messages load.

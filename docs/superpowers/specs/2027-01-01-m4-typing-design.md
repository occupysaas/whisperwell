# M4, the last part: who is typing

M4's design left typing for U3, and U3 came without it. Designed by Claude under the
maintainer's standing instruction to go ahead; the maintainer hasn't read it yet.

## What it does

- `POST /typing` and `POST /messages/{message_id}/typing` work as in Zulip 13.5, and send the
  events `typing` and `typing_edit_message`. The registration names Zulip's three times: a start
  counts for 45 seconds, is repeated every 30, and ends after 12 seconds without a key.
- A line above the message box says who is writing there. In a whole channel it has those in all
  its topics. People who are muted or turned off aren't in it, and above three people it gives
  no names.
- Two preferences: whether others see it, for channels and direct messages together, and whether
  the person sees it. Both are on at first, as in Zulip.

## Approaches

1. **Through the event log that everything else uses (chosen).** Each start or stop is a row that
   is removed like the others. It works with several servers on one database without anything new.
2. Only in memory, or with `NOTIFY` alone. Fewer writes, but a second way for events, with an
   order and a visibility of its own.

Someone who goes on writing says so every 30 seconds, so the rows stay few.

## Who hears it

Only people who are in the channel, or in the conversation, now. That is checked when it is saved
and again when it is read. Nobody hears it in channels with more than 100 people, as in Zulip.
Whoever may not write in a place can't say that they are typing there, by the same rule as for
messages, and a channel that they can't see looks like one that doesn't exist.

## Left out

Our web app neither says nor shows that someone is changing an earlier message. Other programs can.
Screen readers don't read the line out by themselves, as it changes all the time.

Two things stay as they are: when a page closes while its start is still on the way, the line can
stay for the 45 seconds; and, as in Zulip, a program can say that someone is typing to a group in
which an account is turned off, although a message there would be refused.

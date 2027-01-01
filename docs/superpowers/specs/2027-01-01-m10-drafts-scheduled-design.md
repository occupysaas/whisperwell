# M10: Drafts, scheduled messages and reminders

Issue #21. Designed by Claude under the maintainer's standing instruction to go ahead; the
maintainer hasn't read it yet. It isn't part of 0.1.0 and doesn't merge before that release.

## What it does

- **Send later:** choose a time for a message. Until then it can be read, changed, sent at once or deleted.
- **Reminders:** choose a message and a time, with a note if wanted. The server's bot then writes to
  the person, with a link to the message.
- **Drafts on every device:** what someone writes in one browser is there in another.

All eleven of Zulip's operations for these work as in 13.5, with their events and the state at registration.

## Decision: access is lost before sending

The message **isn't sent**. Everything that sending checks is checked when it is scheduled and again
when its time comes: the account, the channel, the topic, permissions and mentions. If something
refuses it, the message stays in the list as failed, with the reason, and the server's bot tells the
person. They can choose another place or time. Nobody else learns of it. If the account itself is
turned off, nothing is sent and nobody is told.

A reminder comes all the same, because it goes only to the person themselves. It names and links the
message, and quotes it only if they may still read it at that time. This differs from Zulip, which
then sends the text as it was when the reminder was made.

## Approaches to sending at the right time

1. **A table, and each server looks every few seconds (chosen).** A server locks one due row, skips
   those that another has, and saves the message and removes the row in one transaction. So a message
   goes out once, even if a server stops in between.
2. A timer in memory for each message. Exact to the second, but every server would need to know of
   every change, and one has to take over when another stops.
3. An outside queue. One more thing to run, for a few rows a day.

As in Zulip, a message that is more than 10 minutes late, because the server was off, isn't sent but
fails as above: what was right at nine can be wrong at noon. Reminders come late rather than never.

If something unexpected goes wrong, such as a lost connection to the database, the message waits for the
next look, five seconds later, and the others go out meanwhile. After the 10 minutes it fails.

## Send later in the web app

- A clock beside **Send** offers this evening at 18:00, tomorrow and Monday at 9:00, and any other
  time. Times are those of the reader's computer.
- A page lists what is scheduled, the next first. The sidebar links to it while there is something.
- The app changes the text and the time of a message there, not its place. For another place, people
  copy the text. Programs can change the place too.
- **Send now** is an operation of our own, because Zulip has none: the server sends the message as it
  is then and takes it off the list, both or neither. A refused one stays in the list.
- An hour that the clocks skip in spring counts as the one after it, and of one that comes twice in
  autumn, the first counts. The list shows what was meant.

## Drafts

The browser still saves each change at once, so nothing waits for the server and writing works
without a connection. Two seconds after the last change, and when the page closes, it goes to the
server. The newest change of a place wins, by its time. Someone who turns off Zulip's setting
`enable_drafts_synchronization` keeps drafts in the browser only.

Zulip's drafts have a channel and a topic, but not the view where they were written. A draft from
elsewhere appears in its topic, or in the whole channel if it has no topic yet.

A draft in the browser remembers its number on the server and which of its changes the server has.
So a change made without a connection is still sent after a restart, a sent message's draft is
deleted even if the page closed first, and two tabs don't save the same draft twice. While someone
writes, changes from elsewhere don't touch their text. If two other programs have a draft for the
same place, the newest shows, and the other stays on the server.

Signing out first sends the last change, and still deletes the drafts in the browser. Those on the server stay, and are there after
the next sign-in. A person can have 1,000 of them.

## Files

Files that no message links to are never cleaned up here, so a scheduled message or a draft needs
nothing for that. A file becomes readable for others when the message is sent, not before.

## Parts, each with its own pull request

1. Send later: the table, the operations, the sending, and comparison with a real Zulip.
2. Send later in the web app: a menu beside **Send**, and a page with what is scheduled.
3. Reminders, on the server and in a message's menu.
4. Drafts, on the server and in the web app.

## Left out

- Repeating messages, as the brief says.
- Scheduled messages, reminders and drafts in exports and imports.

# N1: Notifications in the browser and by email

Item: [N1](../../paths/n1-email-notifications.md). Settled by Claude on the maintainer's standing instruction, not read by them yet.

Someone who isn't looking at Whisperwell should learn of what is meant for them, once, in the way they chose, and of nothing else.

## In four parts

1. **In the browser**: a notification on the screen and a sound. Only the web app changes, because the settings and the flags of messages are there. First, since people who try the preview meet it first.
2. **By email**: what someone missed while they were away.
3. **A reply address**: answering such an email writes in the conversation. It needs a way for mail to come in.
4. **Alert words**: the three operations, the flag on messages, and both ways of telling.

Not here: digests, push notifications for phones (P3), and notifications while no page is open. Those need a service worker and a push service.

## Who is told

Zulip's rules (`message_notifications.ts`, `notification_data.py`), the same for the screen, the sound and email. Each of the three has its own switches.

- Never about one's own messages, those of someone they muted, or what is read already.
- **Direct messages and mentions**, of the person or of a group with them: `enable_desktop_notifications`, `enable_sounds`, `enable_offline_email_notifications`. A mention counts in muted channels and topics too.
- **`@all` and `@topic`** count as mentions if `wildcard_mentions_notify` says so, or the channel's own setting. In a followed topic, `enable_followed_topic_wildcard_mentions_notify` can say so too.
- **Followed topics**: `enable_followed_topic_…`. Following beats a muted channel.
- **Everything in a channel**: `enable_stream_…`, or the channel's own setting, which wins. Not in muted topics, nor in muted channels except in topics that are unmuted.

## Part 1: In the browser

**Approaches.** Zulip decides in each open tab, so three tabs ring three times. A shared worker could decide for all, but some phones have none and it would need its own connection. We decide in each tab and let the browser's locks choose one tab for each message. Without locks (a server without HTTPS) there are no notifications on the screen either.

- **The tab that has the focus** decides alone. The others ask whether there is one, and wait a moment for its answer. If it shows the message's conversation, nobody is told: the person is looking at it. Without such a tab, the first one tells and notes the message's number for the others, also for one that the browser had put to sleep.
- **A notification** has the sender and the place as its title, and the text without formatting, up to 200 characters. Text behind a spoiler stays hidden. If `pm_content_in_desktop_notifications` is off, a direct message says only that it came. A newer one of the same conversation takes the place of the older one.
- **A click** opens the message in the tab that showed it. A notification goes away when nothing in its conversation is unread any more, wherever it was read.
- **The sound** is two soft tones that the page makes itself: no file, and none of Zulip's sounds. At most one in two seconds. `notification_sound` set to `none` by another program turns it off, and choosing a sound here turns it on again.
- **After a break**, what the queue still brings is told like anything else. What came with a new start is not: it is in the inbox.

**Asking for permission.** Browsers show their question only after a click, and block sites that ask at once. The inbox shows a line, *Get a notification when someone writes to you*, with **Turn on** and **Not now**. Either makes it go away in this browser for good.

**Your account > Notifications**, a new tab:

- What this browser allows: a button to turn it on, or how to undo a block, or that it can't. With permission, a button to try it.
- A table: direct messages and mentions, followed topics, all channel messages. For each: on the screen, sound, and later email.
- `@all` and `@topic` count as mentions, also only in followed topics. Show the text of direct messages.

**A channel's page**, for those in it: all messages on the screen, all messages with a sound. They show what applies now. A choice there is the channel's own from then on.

**Not in this part:** a mention that is added when a message is edited. Zulip tells about it, but the event for an edit says less here. The email part looks at edits, the browser doesn't. Chrome on Android shows notifications only through a service worker, so there the page says that the browser can't.

## Part 2: By email

**How long to wait** (the item's open decision): two minutes, as in Zulip, and everyone can choose (`email_notifications_batching_period_seconds`). What someone reads or loses meanwhile isn't sent.

**Approaches.** Deciding while a message is being sent makes each message to a large channel slower. Looking through all unread messages from time to time gets slower as they pile up. So: a trigger notes the number of each new message in a small table, in the same transaction. A job takes them every few seconds and keeps whom each could concern, and when to look again. A second step decides with one query about everything that waits for a person, and sends what they still want. Both survive a restart, and with several servers a row is taken by one of them only.

- **The rules are asked when an email is due,** not when the message comes. So a setting, a mute or a permission that changed meanwhile counts.
- **Away** means no active report for 140 seconds at that time. For someone who is there, the email waits, and an hour after it was due it isn't sent any more. Zulip looks when the message comes. Someone whose presence is off counts as away: then only reading keeps the email from being sent.
- **One email for each conversation**, with up to 20 messages, their senders, and a button that opens it. Emails of one conversation form a thread.
- **The text** is left out if the person or the organization wants so (`message_content_in_email_notifications`, `realm_message_content_allowed_in_email_notifications`). Then the email doesn't name people or places either.
- What someone may no longer read when it is sent isn't sent. The check is the one that reading has.
- Each email has a link that turns them off without signing in, which mail programs also offer as a button. Opening it only shows a page with a button, because programs that check links open them too.
- **If the mail server fails**, it's tried again for a day. An email that may have been sent already isn't sent twice.
- Not for bots, accounts that are off, or a server without email.

## Part 3: Answering an email

An answer to such an email is written in the conversation, as if the person had sent it in the app.

**How mail comes in: approaches.** A mail server of our own needs a public port and DNS records, and has to deal with spam. A program that the mail server starts for each email works only if both are on one machine. Reading a mailbox works with any provider, needs no open port, and nothing is lost while the server is off. So: the server looks into a mailbox over IMAP every 30 seconds. Without one, emails have no reply address, as before.

- **Settings:** `WHISPERWELL_REPLY_ADDRESS` and `WHISPERWELL_IMAP_ADDR`, `_USERNAME`, `_PASSWORD`, `_TLS`. Sign-in with OAuth is left for later.
- **Each email has an address of its own,** with a random token for one person and one message. We keep only its hash, for 60 days. The message says where the answer goes, so it follows a move.
- **Who may answer:** the sender has to be the person's own address too, so a forwarded email isn't enough. An address can be forged, which is why the token is what counts. The usual permissions apply, at the time of the answer.
- **What is written:** the text above the line "Write your answer above this line", without the programs' "On Friday … wrote" and an obvious signature. Files are left out.
- **When it isn't sent,** a message from the server's bot says so. Holiday notices and other automatic emails are ignored, as are addresses that don't work any more.
- **Nothing is written twice,** also if the server stops in the middle. Of several servers, one reads the mailbox. Answers that were sent are marked as deleted; other emails stay as they are. An email that can't be read is tried again later, and the others don't wait for it.

## Part 4: Alert words

Words that someone waits for. A message with one is told like a mention, on the screen and with a sound, but not by email, as in Zulip.

**Approaches.** The browser could look for the words itself, but then other programs, searching (`is:alerted`) and messages from before wouldn't know. So the server marks messages when they are sent or edited, with the flag that Zulip has. It splits the text into words once and finds the watched ones by an index. Only those get the rule for borders. So a message costs about the same however many words people watch.

- **Borders** are spaces and punctuation, as in Zulip, so `lunch` isn't found in `example.com/lunch`, but `example` is in `www.example.com`. For Chinese, Japanese, Korean and Thai, which write without spaces, a word counts anywhere.
- **At most 100 words** for each person, of 100 characters.
- The words are highlighted in messages with the flag.
- **A mention that an edit adds** sends an email to those who weren't mentioned before.

## Tests

- The rules: a table of cases, each setting on and off, with muted, unmuted and followed.
- Browser tests: a direct message in another conversation is told and opens on a click, nothing is told in the open one, two tabs tell once, reading elsewhere takes it away.
- Answers: texts as common programs send them, someone else's address, permissions, a move, an email that comes again.
- Email: the parity cases of Zulip's rules, permissions lost while waiting, a restart between both steps, two servers, a mail server that fails.

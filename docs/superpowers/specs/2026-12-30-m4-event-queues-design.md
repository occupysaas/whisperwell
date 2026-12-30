# M4: Live events

Issue: [#15](https://github.com/occupysaas/whisperwell/issues/15). Brief: [m4-event-queues.md](../../paths/m4-event-queues.md).

Programs register a queue, get the state of the server, and wait for what changes. Zulip's apps do nothing without it. Read in Zulip 13.5: `zerver/tornado/event_queue.py`, `zerver/tornado/views.py`, `zerver/lib/events.py`, `zerver/lib/narrow_predicate.py`, `zerver/views/events_register.py`.

The maintainer asked for work to go on without questions, so the decisions below are recommendations that I followed. They're listed at the end.

## Goals

- `register-queue`, `get-events` and `delete-queue` work as Zulip's apps expect.
- A queue survives a restart, and any server can answer for it.
- Nobody gets an event about something that they can't see.
- Thousands of people can be online on one server.

Not here: push notifications, unread counts and flags (M5), editing (M6), presence and typing (U3), and the web app.

## How queues survive a restart and more than one server

| Way | For | Against |
|---|---|---|
| 1. As Zulip: queues in the memory of one process, written to a file when it stops | Fast | A crash loses them, and each person belongs to one process |
| **2. One log of events in PostgreSQL. A queue is a place in it** | Survives crashes, and all servers are equal. No new service | Order needs care, see below |
| 3. A message broker, such as Redis or NATS | Made for this | One more service to run, and what it sends isn't saved together with the change |

**2.** An event is saved in the same transaction as its change, so there is never one without the other.

### Order

A reader goes on from the last number it saw, so a smaller number must never appear later. Ordinary numbers do that: they're given out before a transaction ends. I tried three ways, with 20 writers:

| Numbers | Missed by a reader | Events a second, on a disk that is waited for |
|---|---|---|
| Ordinary ones | 17,342 of 45,904 | |
| Given at commit, under a lock | 0 of 43,031 | 250 to 290, because all commits wait for each other |
| **Given afterwards, in batches, by one server at a time** | 0 of 16,780 | 2,800 |

So events are saved without a place. After a commit, whichever server hears of it numbers all that are there:

1. In a transaction with `READ COMMITTED`, take a lock that lasts until the commit.
2. In a **new statement**, so that it sees what the server before it did, find the events without a place, in the order in which they were saved, and give each the next one.
3. Commit.

A second server waits for the lock and then finds nothing left, or what came since. A change that waited for another one saved its events later, so it also has the later place. This adds about 10 ms (22 ms for the slowest hundredth). Nothing depends on which server does it, and there is no leader to choose.

### The number that programs see

It's `place × 65,536`, plus a small number. That fits into the 53 bits that JavaScript has, for 137 billion events.

- The small number is 0 for most events. If one change becomes two events for a program, such as an archived channel for older ones, they are 0 and 1.
- **A heartbeat** comes after everything that this request has looked through, whether it was for this queue or not: that place, and a small number from 256 on, one more than the last. If a program goes on from there, it goes on from that place, so nothing between is lost. After 65,279 heartbeats without any event on the server, which takes five weeks, the number stays the same. It never reaches the next place.

The server can read the place from the number, so it saves nothing when it delivers, and any server can go on. Two things follow, and both are fine:

- Programs can tell how much happens on the server. Message numbers show that already, here and in Zulip.
- A program that mixes up the numbers of two of its queues isn't told so, unless the number is larger than any given out, or smaller than what was confirmed. Zulip notices more of these mistakes.

### Hearing of events

The server that saved something numbers it right after its commit. If it stops before that, any other one does, because all of them look every second. The transaction that numbers also sends a `NOTIFY`. PostgreSQL makes all transactions with a `NOTIFY` commit one after the other, but these do so anyway. Only lost access sends one with the change itself, because it's rare and matters at once.

Each server has one connection that listens (`LISTEN`), and it also reads the log every second in case that a `NOTIFY` was lost. It reads new events once for all its waiting requests, asks the database once for each event who gets it, and wakes only those.

**Memory and log.** The newest events stay in memory: one range without gaps, and the server knows its first and last place. A request that goes on from within the range uses it. Any other reads at most 1,000 events from the log, and then looks again. So a range that moves on in the meantime doesn't matter.

## Tables

- **`events`**: place (null until given), kind, time, what it concerns, and who gets it.
- **`event_queues`**: name (random, 128 bits), person, what they asked for, how long it lives, the last number that the program has confirmed, and when it last asked.

**An event names what changed, and has no content**: message 7, or the name of channel 3. The content is read when it's sent, with the rights and values of that moment, so an old address or name never reaches someone who may not see it now. After a break, a program can get the newest value twice instead of two values, and ends up with the same. Two things are saved with the event, because nobody can read them later: the name of a channel that somebody loses, and the old and new name when a channel is renamed. Zulip's programs find channels by the old one.

**What is shared:** the text of a message is made once for each combination of options. Flags, `local_message_id` and what depends on the reader are added for each queue.

**Who gets it** is a rule, not a list: a channel's people, a conversation, everyone, everyone but guests, administrators, or certain people. A list for a channel with 5,000 people would be larger than the event.

**How long:**

- A queue ends after 10 minutes without a request, or what was asked for: up to 7 days, and 12 hours for `mobile`. Servers write once a minute, together, which queues were used or have a request waiting. A queue ends two minutes later than promised, so it never ends too early because of that.
- Turning off an account ends its queues.
- A person has at most 200 queues. If there are more, those that were unused for the longest time end.
- An event stays while a queue needs it, and at least for 15 minutes. `register` may take one minute, so it can't lose an event to the clean-up.
- After 7 days, or if there are more than 5 million, the oldest go in any case. A queue that needed one of them has ended: the program gets `BAD_EVENT_QUEUE_ID` and registers again, as after a long break. So a program that never confirms anything can't fill the disk. A new queue whose events are gone already has ended in the same way.

## Who may see an event

Two questions, and both must be answered with yes:

1. **Was it for them when it happened?** Someone who joins a channel doesn't get its older messages as if they were new.
2. **May they see it when it's sent?** Someone who has lost the right in the meantime gets nothing. Zulip has already put it in their queue.

- **A message** goes to those who are in the channel now, were in it when it arrived there (the times from A1), and may read it. Queues with `all_public_streams`, or with a filter, also get the messages of public channels that the person may open, as in Zulip. The event says whether the channel was public when the message arrived. A channel that becomes public later doesn't send its older messages to them.
- **After a break** the same two questions are asked for that person and the log.
- **A queue belongs to its person.** For anyone else it answers like one that doesn't exist, with `BAD_EVENT_QUEUE_ID`.
- **Losing access** is in the log too: an account that was deactivated, a key or session that ended, a queue that was deleted, and every change of who is in a channel. What memory knows about who gets an event isn't used after such a change. It's saved with the change, so it comes before all that happens later. Every server then checks the waiting requests of that person again, each with its own key or session, and ends those that aren't valid. Nobody else notices.
- **Being let in or out of a channel** and a message there wait for each other already (M2). So the event about the channel comes before its first message.

## The operations

**`GET /events`** waits up to 45 to 55 seconds, by chance, and then answers with a `heartbeat`. It answers at once with `dont_block`, or if there is something. A new request for the same queue ends the one that waits. If that one is on another server, it goes on until its next event or heartbeat, and both say the same.

- Asking for something older than what was confirmed: `An event newer than … has already been pruned!`
- A number that hasn't been given out: `Event … was not in this queue`.
- Zulip also makes a queue here if `queue_id` is missing and `dont_block` is set. Its documentation doesn't have that, and neither do we.

**`POST /register`** makes the queue and reads the state in one transaction with one snapshot (`REPEATABLE READ`). In that snapshot some events have a place, and some may be saved but have none yet. The queue starts after the newest place, and **remembers the others by their row**, to leave them out later. So what the state has comes in no event, and what it doesn't have does. Zulip applies events to the state instead, in 1,100 lines that must agree with everything else.

The code that reads channels, people and groups takes the transaction for that. Now some of it asks the database by itself.

State is asked for by type (`fetch_event_types`, or else `event_types`). `docs/compat/register.md` will list every field of Zulip's answer, and for each what we answer: the value; Zulip's own value for "there is none", if that is true here, such as an empty list; or that it's missing, until which item. Nothing is left out silently, and nothing is made up. A test compares the list with the contract. Whether the phone apps start with it is checked in P1.

**Filters** (`narrow`): `channel` or `stream`, `topic`, `sender`, and `is` with `dm`, `private` and `resolved`. `is:starred`, `is:unread`, `is:mentioned` and `is:alerted` are refused until M5, as in `get-messages`.

`queue_id` and `local_id` work when sending: the sender's own queue gets `local_message_id` with the event.

## Events in this item

| About | Events |
|---|---|
| Messages | `message` |
| Channels | `stream` (create, update, delete), `subscription` (add, remove, update, peer_add, peer_remove), `channel_folder` |
| People | `realm_user` (add, update, remove) |
| Groups | `user_group` and its members and groups inside |
| The organization | `realm` for permissions, `invites_changed` |
| Queues | `heartbeat`, `restart` |

A channel appears and disappears for people when they're let in or taken out, become a guest, or when it turns private. Zulip has one place in its code for each of these. Here one function compares which channels someone knows before and after a change, and makes the events from the difference. A test does random changes and checks that the state of a program that only listens is the same as that of a new one.

### Channels, in detail

To *know* a channel is to see its name and settings, as `channels_for` in the database says. It can change through the channel, its settings, who is in it, a role, an account, and who is in which group.

**Comparing.** The state before a change is needed at its end. Three ways:

| Way | For | Against |
|---|---|---|
| 1. A table of everyone and every channel that they know | The old state is always there | Millions of rows, and one more truth that can be wrong |
| 2. Whoever changes something says before it what it is about | Simple | Can be forgotten |
| **3. Triggers note it right before each row changes, and only the first note counts** | Nobody can forget it, and it only looks at what is concerned | Rows changed one by one cost more |

**3.** A trigger for a row runs before that row changes. If another row of the same statement has changed something about a person and a channel already, its trigger has noted that before. So the first note is always the state before the transaction. Triggers are on channels, on who is in them, on roles and accounts, and on groups. For a group, only private channels count whose settings lead to it, and most groups have none. Whoever adds or removes many people notes them all at once first, which is only faster.

A trigger at the commit compares the notes with the state then, and saves the events. What is undone in the same transaction makes none. All these changes run one at a time, under the lock on the administration. The triggers take it if the caller hasn't, and refuse a transaction that isn't `READ COMMITTED`.

A setting that names people shows only those whose account is on. So turning an account off or on also sends `stream` update for such settings.

With 5,000 people, 1,000 channels and a busy computer, a change of one channel or of who is in it takes up to 0.1 seconds, turning off an account 1.2, and putting everyone into a channel 3.8 instead of 2.0.

**Order at the commit**, for each person: `stream` create, `subscription` add, `peer_add`, updates, `peer_remove`, `subscription` remove, `stream` delete. So a program always knows a channel before it hears of anything in it.

| Change | Who | Event |
|---|---|---|
| Now knows the channel | They | `stream` create, and `peer_add` with all who were in it before |
| Doesn't know it any more | They | `stream` delete, with its number only |
| Is in it, or isn't any more | They | `subscription` add or remove |
| The same | All others who know it | `peer_add` or `peer_remove` |
| Name, description, privacy, folder, settings and so on | All who know it and did before | `stream` update, one for each. A new group that may send also changes the two old fields for that |
| Archived, or back | All who know it | `stream` update for programs that know archived channels. The others hear nothing about it while it's archived. They get delete, or create, `peer_add` and, for those in it, `subscription` add: they forgot all of that |
| Default channels | All but guests | `default_streams` with the new list |
| Becomes a guest, or isn't one any more | They | `default_streams`, empty for guests |
| Own settings, such as muted | They | `subscription` update. Muting also sends the old `in_home_view` |
| Folders | Everyone | `channel_folder` add, update, reorder |

**Who gets it is asked twice**, as for messages. Each event saves who knew the channel when it happened: for a private channel a list, and for a public one "everyone but these", with the guests of that moment. Whoever was away, lost the channel and is back doesn't hear who came and went in between. They get a `create` and everyone who is in it now. When an event is sent, they must still know the channel. Only `delete` and `remove` are always sent.

**The name of a channel that somebody left** is saved with `remove`, as it was then. They may not see a later one.

**What is read when it's sent:** the newest values. Once for everyone, but for each person alone what depends on them: their own settings of a channel, and the first message that they may read.

**State:** `subscriptions`, `unsubscribed` and `never_subscribed`, `streams`, `channel_folders` and `realm_default_streams`. `include_subscribers` works, and `partial` gives everyone, as in `get-subscriptions`. Marking messages as read when somebody leaves is for M5.

### People, groups and the organization, in detail

- **People:** a trigger on accounts saves the events at once: `realm_user` add, and update for a name, address, role, time zone, owner of a bot, and for accounts that end or come back. The row is locked by then, so the order for one person is right. Everyone hears them, guests too, because guests see everyone.
- **Addresses:** each program gets an address only if its person may see it when the event is sent, and `null` otherwise. If a role changes what somebody sees, they get events with the addresses that they see now, or with `null` for those that are hidden again. Up to 200 people are in one saved event. Zulip sends nothing there. Changes of a role and of who may see an address wait for each other, because the answer needs both.
- **Groups** are compared at the commit, as channels are, and before them, because a channel can name a new group. A new group is one event with everyone who was in it then, saved with the event, because programs also hear what changed later. If an account ends, programs take the person out of all groups and settings by themselves, as in Zulip. If it comes back, they hear of its groups, and of settings that name it.
- **Groups that are turned off:** programs that know them hear `deactivated`. Others hear remove, and add when it comes back.
- **Permissions:** `realm` update_dict for each. **Invitations:** `invites_changed` to administrators and to whoever made it, once for each transaction.
- **Signing in:** `realm` events if passwords are turned on or off, and if the domains that need no invitation change. Providers are in the server's configuration.
- **`restart`:** queues stay through a restart, so programs miss nothing. They are only told if the server has another version than before. `server_generation` is since when that version runs.
- **State:** `docs/compat/register.md` has a row for each of the 217 fields: 73 with a value, 64 where nobody can have or set the thing yet and Zulip's own word for none is true, 66 that a later item brings, and 14 left out. A test holds the page to the API's description and to a real answer.

## Load

- One request that waits is a goroutine and a connection, about 30 kB. 5,000 are 150 MB, more or less.
- An event for a channel of 5,000 people wakes 5,000 requests. That is one question to the database about who gets it, not 5,000, and nothing is written.
- **Asking again** needs a check of the key or session, as every request does. The first version of this design wanted to remember checks for a minute. The test below shows that this isn't needed, so every request asks. A waiting request ends when its session does.
- **Test, by hand:** 5,000 people online on this computer, on a database that waits for the disk. For ten minutes, 20 messages a second to channels of 10 to 500 people, and one every five seconds to all. The aim: 99 of 100 events arrive within 500 ms, and none is missing or comes twice.
- **Bad cases**, also by hand: one of two servers is killed and all of its people come back at once.
- `go run ./test/load` is that test. CI has a smaller one instead, with many writers and readers, two servers, and one of them replaced again and again. It measures no times.

### Results

5,000 people, 50 channels, and a database that waits for the disk. Everything ran on one computer, together with the program that plays the people.

| | Events | Missing, twice or out of order | Half within | 99 of 100 within | The last after |
|---|---|---|---|---|---|
| Computer mostly free, 100 seconds | 181,840 | 0 | 65 ms | 364 ms | 0.7 s |
| Other builds on all processors, 4 minutes | 444,617 | 0 | 79 ms | 695 ms | 1.7 s |
| The same and out of memory, 10 minutes | 1,137,993 | 0 | 106 ms | 2.2 s | 4.9 s |
| The same, two servers, one killed and started again, 3 minutes | 332,937 | 0 | 149 ms | 6.0 s | 8.6 s |

- **The aim of 500 ms was only met on the free computer**, and only for 100 seconds. The last two rows are from before the changes after the review. The ten minutes should be repeated on a computer that does nothing else.
- The server needed about 290 MB, and 23 connections to the database.
- The first run took 12 seconds for the slowest hundredth: once a minute every key saves when it was last used, and 5,000 waited for the disk. Now that doesn't wait.
- Not measured: programs that read slowly, and how much the database writes.

## Testing

- **Order:** many writers, two servers, one killed while numbering, heartbeats at any moment, and a memory so small that it moves on during a request. Every queue has every event once and in order.
- **`register`** while others change things, with events that have no place yet: the state and the events together have each change once.
- **Who sees what:** a table of events and people, as for reading, each also after a break and with `all_public_streams`. Rights that end between saving and sending.
- **State and events agree**, by random changes, as above.
- **Against a real Zulip:** registering, heartbeats apart, errors, the cases for A1 that wait for this item, and the events of each change above.
- **Zulip's own Python library** gets messages live in CI.

## Build order

1. **The log and messages:** tables, numbering, the three operations, `message`, `heartbeat`, filters, the state for `message`, the load test.
2. **Channels:** `stream`, `subscription`, `channel_folder`, and their state.
3. **People, groups and the organization**, with their state, and the random test over everything. This closes the issue.

## Decisions for the maintainer

- PostgreSQL holds the events, and no broker is needed.
- Numbers of events are large and don't start at 0. They show how much happens on the server, as message numbers do.
- Rights are asked for when an event is sent, which is stricter than Zulip.
- Events are kept for 7 days at most, or 5 million of them.

## Review

Codex reviewed it twice. In the first version it found 16 problems. 14 changed the design, most of all the numbers, `register`, content and access. Two are answered here instead: numbers of another queue (above, at the numbers), and queues made by `GET /events`, which Zulip doesn't document. In the second it found five smaller ones, and all are changed. In the details for channels it found six, among them two ways to see something of a private channel, and all are changed. Of the code for channels it found six problems. Five are changed. The sixth isn't one: Zulip sends `null` for unset settings when somebody joins, also to older programs.

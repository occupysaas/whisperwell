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

So events are saved without a number. After a commit, whichever server hears of it takes a lock and numbers all that are there, in the order in which they were saved. A second server waits for the lock and then finds nothing left, or what came since. This adds about 10 ms (22 ms for the slowest hundredth). Nothing depends on which server does it, and there is no leader to choose.

An event has the same number in every queue. Zulip counts from 0 in each. Its documentation promises only that numbers grow, and that gaps are possible.

### Hearing of events

Each server has one connection that listens (`LISTEN`). Whoever saved something sends a `NOTIFY` after its commit, not in the transaction, because PostgreSQL makes all transactions with a `NOTIFY` commit one after the other. If a server stops between the two, the next `NOTIFY`, or a look every second, finds the events.

After numbering, a second `NOTIFY` tells every server to read on. Each server reads new events once for all its waiting requests, works out who gets them, and wakes only those. The newest events stay in memory, within a limit. A request that goes on from before that reads the log.

## Tables

- **`events`**: number (null until given), kind, time, what it concerns, who gets it, and content.
- **`event_queues`**: number (random, 128 bits), person, what they asked for, how long it lives, the last number that the program has confirmed, and when it last asked.

**Messages are only named** in an event, not copied. The content is built when it's sent, once for each combination of options. Other events have their content as it was.

**Who gets it** is a rule, not a list: a channel's people, a conversation, everyone, everyone but guests, administrators, or certain people. A list for a channel with 5,000 people would be larger than the message.

**How long:** a queue ends after 10 minutes without a request, or what was asked for: up to 7 days, and 12 hours for `mobile`. Events go when no queue needs them. `last asked` is written at most once a minute for each queue, together for all of them.

## Who may see an event

It's decided when it's sent, not when it's saved, and with the same functions as reading:

- **A message** goes to those whom `audience(message)` names: in the channel now, and allowed to read it. With `all_public_streams`, also the messages of public channels that the person may open.
- **Someone who has left** a private channel before the event was sent doesn't get it. Zulip has already put it in their queue. This is stricter, and safe: programs also get the event that they left.
- **From the log**, after a break, the same question is asked again for that person. A queue is never a way around a rule that has changed since.
- **A queue belongs to its person.** For anyone else it answers like one that doesn't exist, with `BAD_EVENT_QUEUE_ID`.
- **Someone who is deactivated, or whose key ends**, gets nothing more. Waiting requests end with the queue, and don't wait for the next event.

## The operations

**`GET /events`** waits up to 45 to 55 seconds, by chance, and then answers with a `heartbeat`, which has a number as in Zulip. It answers at once with `dont_block`, or if there is something. A new request for the same queue ends the one that waits.

- Asking for something older than what was confirmed: `An event newer than … has already been pruned!`
- A number that was never in this queue: `Event … was not in this queue`. Here only a number that hasn't been given out counts, because a queue doesn't remember which events others got.
- A heartbeat needs a number that no other event has and that comes in order. It gets the number of the newest event that this server has read. It isn't saved. Going on from it misses nothing.

**`POST /register`** makes the queue first and then reads the state, both in one transaction with one snapshot. The place of the queue is the newest number in that snapshot. Events that are saved but not yet numbered in it come later, although the state has them already. So an event can tell what the state says already, but none is missing. Programs handle that, because the same happens in Zulip when two changes meet. Zulip instead applies the events to the state itself, in 1,100 lines that must agree with everything else.

State is asked for by type (`fetch_event_types`, or else `event_types`). Types that later items bring are answered with what is true now, such as an empty list, never with invented data. If there is nothing true to say, the field is missing, and `docs/compat/decisions.md` has it.

**Filters** (`narrow`): `channel`, `topic`, `sender`, and `is` with `dm` and `resolved`. `is:starred`, `is:unread`, `is:mentioned` and `is:alerted` are refused until M5, as in `get-messages`.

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

## Load

- One request that waits is a goroutine and a connection, about 30 kB. 5,000 are 150 MB, more or less.
- An event for a channel of 5,000 people wakes 5,000 requests. The content is made once for each combination of options and written 5,000 times.
- **Test, by hand:** 5,000 people online on this computer, on a database that waits for the disk. 20 messages a second for ten minutes, to large and small channels. The aim: 99 of 100 events arrive within 500 ms, and none is missing or comes twice. Then the same with two servers, one of which is killed. The times are written down here.
- CI has a small one with 200 people, which measures no times.

## Testing

- **Order:** many writers, two servers, one killed while numbering. Every queue has every event once and in order.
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
- Numbers are the same in all queues, and don't start at 0.
- An event can tell what the state of `register` says already.
- Rights are asked for when an event is sent, which is stricter than Zulip.

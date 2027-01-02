# S3: Slack events and socket mode

Design for [S3](../../paths/s3-slack-events.md), issue #38.

**Status:** written and settled by Claude under the maintainer's standing permission (2027-01-01). The maintainer hasn't read it yet.

## Intent

A program made for Slack hears what happens without asking: by a web request to its address, or over a connection that it
opens itself. The second way needs no address that the internet can reach. With Slack's libraries, only the address of the server and the keys change.

## Who gets events

An ordinary bot, if its owner or an administrator chooses a way and at least one event. The bot hears only what it may read, by the rights of the moment when an
event is sent. As in Slack, it hears messages and reactions of the channels that it's in, and of its own conversations. It also hears its own messages, with its `bot_id`, as in
Slack, and the libraries skip them.

| Event | When |
|---|---|
| `message.channels`, `message.groups`, `message.im`, `message.mpim` | A new message, a changed text (`message_changed`), a deleted one (`message_deleted`) |
| `app_mention` | Someone mentions the bot by name in a channel that it's in |
| `reaction_added`, `reaction_removed` | |
| `member_joined_channel`, `member_left_channel` | |
| `channel_created`, `channel_rename`, `channel_archive`, `channel_unarchive` | Only for channels that the bot may know of |
| `team_join`, `user_change` | |

Private channels have `group_rename`, `group_archive` and `group_unarchive`, as in Slack. A move to another topic is no event, since Slack has none. A text that is changed in the
same step as a move isn't one either, and neither is deleting a whole topic or old messages by rule. Commands and buttons belong to S4.

## Where events come from

| Choice | |
|---|---|
| Write a row for each bot as part of each change | Every message would wait for it, also where nobody uses this |
| Keep a live event queue for each bot, as programs for Zulip do | It ends after ten minutes without a reader, so a restart could lose events |
| **Read our event log, and remember how far** (chosen) | The log is there already. Costs nothing without such bots |

One server at a time reads on from the saved place and writes a row for each bot and event into `slack_events`. The place is saved in the same step, so an event is neither lost
nor written twice. `clean_events` removes what every queue has read after 15 minutes, so it has to count this place as well. Its limits of 7 days and of the size of the log stay. A row has only numbers. The content is read when it's sent, so a message that was deleted or moved out of reach isn't sent.

## By web request

- Slack's libraries check the signature of the very first request. So the keys are made first, and the address is saved in a second step.
- When an address is saved, we send `url_verification`. The address is only accepted if the `challenge` comes back.
- Addresses follow the rules of outgoing webhooks (B2): HTTPS on the internet, or sites that whoever runs the server lists. No redirects.
- `X-Slack-Signature` is `v0=` and the HMAC-SHA256 of `v0:TIMESTAMP:BODY` with the signing secret, and `X-Slack-Request-Timestamp` has the time. The secret is shown once.

**Retries**, the decision that the brief asks for. They are Slack's: an answer has to come within 3 seconds with a status from 200 to 299. Otherwise we try again almost at
once, after 1 minute and after 5 minutes, with `X-Slack-Retry-Num` and `X-Slack-Retry-Reason`. `X-Slack-No-Retry: 1` in an answer ends that. An event keeps its `event_id`. What is
more than an hour old is dropped. The owner hears of failures at most once an hour, with the status only. We don't turn a bot off by ourselves, as Slack does.

## By socket

- A second key, which begins with `xapp-`, is only for `apps.connections.open`. We save its hash.
- The answer has an address that works once and for a minute. It carries a secret, so it isn't written to logs.
- After `hello`, each event comes in an envelope, and the program confirms its `envelope_id`. Without that within 3 seconds, the event is tried again by the same rules, with `retry_attempt` and `retry_reason`.
- A bot can have 10 connections at each server, and each event goes to one of them. A connection sends the next event when the last one is confirmed. While there's none, events wait, up to an hour.
- We ping every 10 seconds, as the library gives up after 30. Before a server stops, it sends `disconnect`, and the library opens a new connection.
- A connection ends when its key does, or the bot is turned off or changes to web requests.
- New package: [coder/websocket](https://github.com/coder/websocket) (ISC licence, no dependencies of its own).

## In the app

The form of a bot gets a part "Events for programs made for Slack": the way, the address, the events. Keys are shown once, as the others. Each change is in the audit log without keys.

## Left out

Events for several workspaces, `authorizations` besides the one of this bot, Slack's older RTM connection, events of files, pins and emoji.

## Checks

Our own tests with a small server as the program: each event, and each case without one; rights that change before sending; the signature;
each retry; a restart. Slack's libraries for Node, unchanged: `@slack/socket-mode` in CI, with a connection that we end in between. How long a message takes to save with and without such bots.

## Steps

1. Settings, keys, the reader of the log, web requests.
2. The socket.
3. The app, the guide, the check with Slack's library.

## Changed while building

- The settings are a dialog of their own beside the bot, not a part of the form for its name. It has no button for new keys: turning it off and on does that.
- Who may change them is the same as for the bot's API key, since the keys let a program read what the bot reads. The owner gets a message about
  new keys, and the audit log has the first 8 characters of the connection key's hash.
- The owner also hears when events are lost, at most once an hour together with the other warnings about the bot.
- `POST` turns events on and makes the keys, and `PUT` changes the rest. So an old open page can't overwrite what someone else set up.
- Which events a program wants is asked again at the moment of sending, like the bot's rights. New keys end each connection and each address for one
  that an old key got, also while many events wait. A connection can confirm only events that it got.
- Events older than an hour are dropped once a minute, and that is when the owner hears of it.

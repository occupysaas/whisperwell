# B1: Bots and incoming webhooks

Design for [B1](../../paths/b1-bots-webhooks.md), issue #32.

**Status:** written and settled by Claude under the maintainer's standing permission
(2026-12-31). The maintainer hasn't read it yet.

## Intent

A team can let its other tools write in a channel in two minutes: make a bot, copy an
address, paste it into the tool. Programs written for Zulip get an account of their own
instead of a person's key.

## What is there

Accounts know that they're bots, which kind, and who owns them. Deactivating someone
deactivates their bots. Messages, channels, reading and limits already treat bots apart.
Missing: every way to make a bot, its key, what its owner may change, and webhooks.

## Kinds of bots

| Kind, with Zulip's number | |
|---|---|
| General (1) | Uses the API with its own rights |
| Incoming webhook (2) | Can only send messages, through a webhook's address or `POST /messages` |
| Outgoing webhook (3) | Refused with "Invalid bot type" until [B2](../../paths/b2-outgoing-webhooks.md) |
| Embedded (4) | Refused. They run Zulip's own Python programs |

## A bot's key

| Choice | What it means |
|---|---|
| Readable at any time, as in Zulip | The database, and every copy of it, holds the key of every bot. A session that someone got hold of reads them all |
| **Shown once, when it's made** (chosen) | Only its hash is saved, like people's keys. Whoever lost it makes a new one, and the old one ends |

- `POST /bots` and `POST /bots/{id}/api_key/regenerate` answer with the key.
  `GET /bots/{id}/api_key` is refused with a reason, and lists of bots have no `api_key`.
- A session may make and replace keys of bots, which closes the open point in
  [decisions.md](../../compat/decisions.md). A bot has fewer rights than its owner, its
  owner gets a message about each new bot and key, and both are in the audit log.
- The key is 32 letters and digits, as Zulip's programs expect.

## Who may do what

- `can_create_bots_group` (at first: members) may make both kinds.
  `can_create_write_only_bots_group` (at first: members) only webhooks. Guests and bots never may.
- The owner and administrators may change a bot, replace its key and turn it off. Only
  administrators change its role and give it to someone else. As in Zulip.
- **A bot never has a higher role than its owner**, also after the owner's role was
  lowered. In Zulip an administrator's bot can outlive their rights.
- The new owner of a bot hears that the previous one may still know the key.
- A bot may replace its own key, as in Zulip. Its owner gets the same message.
- A guest who made bots earlier can see them and turn them off, and nothing else.
- Whoever doesn't know a private channel doesn't see its name in the defaults of a bot.
- At most 100 active bots for each person. Each bot has the same limits as a person.

## Where a bot may write

- The usual rules for channels, by its own rights or those of its owner, as in Zulip. So a
  bot writes in a private channel only if it or its owner is in it.
- `default_sending_stream`, `default_events_register_stream` and
  `default_all_public_streams` are saved and shown as in Zulip. The first one is used when a
  message names no channel.

## Webhooks

`POST /api/v1/external/{name}?api_key=…&stream=…&topic=…`, as in Zulip, so that addresses
people already have need only another host and key. Without `stream`, the bot's owner gets a
direct message.

| Choice | |
|---|---|
| Zulip's most used twenty | Each needs its own upkeep, and most tools can speak Slack's format |
| **`slack_incoming` and `github`** (chosen) | Slack's format covers Grafana, Alertmanager, Sentry, GitLab, Jenkins and most others. GitHub has none |
| Only `slack_incoming` | GitHub is the one that most teams ask for first |

- The key in the address works for this kind of bot alone. It isn't written to our logs.
- `only_events` and `exclude_events` as in Zulip.
- What GitHub reports can come from anyone, so mentions in it don't notify people.
- If the channel is gone or closed to the bot, its owner gets a message, at most once an
  hour for each bot. The same for text that isn't JSON.
- Limits: 5 MiB for each request, and the message's own limit after that. Text is
  shortened, not refused.
- `slack_incoming` answers `ok` as Zulip does. The bot's name and picture are used, never
  `username` or `icon_url` from the request: a webhook must not be able to look like a person.
- GitHub's signature is checked if the bot has a secret for it (`X-Hub-Signature-256`).
  A later part. The key in the address already protects it.

## In the web app

- **Your account > Bots**: the person's bots; make one, copy its key or webhook address
  once, change its name and picture, make a new key, turn it off.
- For a webhook, a form chooses the tool, the channel and the topic, and makes the address.
- **Administration > Bots**: everyone's, with their owners.
- Bots have a small mark beside their name in messages, as people should know that
  nobody is behind it.

## Pull requests in order

| | What |
|---|---|
| 1. Bots | The operations, permissions, state and events `realm_bot`, the kinds' limits |
| 2. Webhooks | The addresses, `slack_incoming`, `github`, messages to the owner |
| 3. The web app | Both pages, and the mark |

Checks: the recorded answers of a real Zulip for each operation and both webhooks; one table
of who may do what (owner, administrator, member, guest, bot, previous owner); a webhook
bot's key against every other operation; a key that ends during a request.

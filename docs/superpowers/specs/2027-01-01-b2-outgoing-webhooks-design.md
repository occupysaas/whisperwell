# B2: Outgoing webhooks and commands

Design for [B2](../../paths/b2-outgoing-webhooks.md), issue #33.

**Status:** written and settled by Claude under the maintainer's standing permission
(2027-01-01). The maintainer hasn't read it yet.

## Intent

A team can ask its own tools something without leaving the conversation: mention a bot, or
type `/deploy staging`, and a small program elsewhere answers. The program only needs to
answer a web request. It needs no connection that stays open, and no library.

## When a bot is called

Only for messages of people, never for those of bots, so two bots can't talk forever.

| | `trigger` |
|---|---|
| Someone writes in a conversation that the bot is in | `direct_message` |
| Someone mentions the bot by name in a channel | `mention` |
| A message in a channel begins with the bot's command | `command`, which Zulip doesn't have |

- Not for silent mentions, mentions of a group or of everyone, nor for edits. As in Zulip.
- In a channel only if the bot can open that channel, or its owner is in it. In Zulip a
  mention also sends messages of private channels to bots that aren't in them.
- Once for each message and bot.

## Commands

| Choice | |
|---|---|
| Our own, such as `/remind` or `/invite` | The app has a button for each already, and Zulip's programs wouldn't know them |
| As in Slack: what someone types isn't shown, and the answer can be for them alone | Needs a second kind of message that no program for Zulip knows |
| **A bot can have one command** (chosen) | `/deploy staging` is an ordinary message, so it works in every program, and everyone sees who asked for what |

- `/me` and `/poll` stay as they are. Those, `/todo` and the ones that Zulip had can't be
  the command of a bot.
- A command has up to 32 small letters, digits, `-` and `_`, can be typed in capitals too, and belongs to one active bot. One
  that is turned off loses it when another bot wants it.
- Whoever types `/` at the start of a message in a channel gets suggestions.
  `GET /whisperwell/1/commands` has them, for everyone who is signed in.
- In direct messages a command does nothing of its own: a bot that is in the conversation is
  called anyway, and no other may read it.

## What is sent

A `POST` in Zulip's format, or in that of Slack's older outgoing webhooks, as in Zulip. The
message is as it is at that moment, so a deleted one isn't sent.

Slack's format for a direct message has the channel's name `directmessage`, as Slack does.
Zulip refuses those.

**Signature.** The `token` in the body proves who sent it, but travels with every request.
So there's a secret as well, which is never sent. The headers follow the public
[Standard Webhooks](https://www.standardwebhooks.com) description, for which libraries
exist in most languages:

- `webhook-id`: the same for each try, so a service can tell a repeated one
- `webhook-timestamp`
- `webhook-signature`: `v1,` and the HMAC-SHA256 of id, timestamp and body

Token and secret are shown once, with the bot's key. A new key that its owner or an
administrator makes replaces all three; a bot that renews its own key keeps the other two. The
database has to keep these two as they are, because we send with them.

## Where to

- The internet, over HTTPS only: each request has a message and the token in it.
- Sites that whoever runs the server lists in `WHISPERWELL_WEBHOOK_SITES`, such as
  `http://10.0.0.5:8080`. Nothing else in a local network.
- The address is checked when it's saved, and again at each connection, since a name can
  lead somewhere else later. Redirects aren't followed.

## The answer

- JSON with `content`, `response_string` or, in Slack's format, `text` becomes the bot's
  message, in the same conversation and topic. `response_not_required`, an empty object and an
  empty body mean that there's none.
- The bot needs the right to write there, by the usual rules. In Zulip it doesn't.
- At most 1 MiB is read. `widget_content` is ignored.

## When it fails

- 10 seconds for each try. Without a connection or answer, and for 429, 502, 503 and 504, it
  is tried again after 5 seconds, 30 seconds and 2 minutes. Other errors are final.
- Then the bot says in the conversation that its service doesn't answer, in the language of
  the person who asked. The owner gets the reason, at most once an hour.
- The reason never has what the service answered, only its status.
- What waited for more than 10 minutes, for example because our server was off, fails.
- Several servers can work at once. One bot has at most four requests at a time, so a slow
  service doesn't hold up the others.

## Who may do what

- `can_create_bots_group`, as in Zulip. The smaller permission for incoming webhooks isn't
  enough.
- The owner and administrators may change address, format and command. If someone else
  changes the address, the owner hears of it, since messages go somewhere else then. Every
  change is in the audit log, without the secrets.
- `services` in `realm_bots` has the address and the format. Its `token` is empty.
  `GET /whisperwell/1/bots/{botId}` has the command too, for the owner and administrators.
- A bot's card says that messages to it leave this server.

## Import and export

An import from Zulip saves address and format of these bots, but leaves them off: nothing
should leave the new server before someone wants that. They get a new token, as in Zulip's own
import. Our export has address and format, without the token. Zulip's format has no place for a
command, so that is set again after a move.

## Left out

Messages only for one person, buttons (S4), Slack's own commands (S2, S3), running code here.

## Checks

Parity with a real Zulip for making and changing such a bot and its events. Our own tests
for the calls, with a small server as the service: each trigger and each case without one;
private channels; the signature; each kind of answer; retries, failure, and expiry;
redirects and addresses in the local network; a bot that is turned off or changed while a
request runs; no answer twice. One browser test from making the bot to its answer.

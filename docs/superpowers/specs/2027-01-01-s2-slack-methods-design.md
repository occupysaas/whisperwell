# S2: Slack's main methods

Design for [S2](../../paths/s2-slack-methods.md), issue #37. It builds what
[S1](2027-01-01-s1-slack-contract-design.md) promises.

**Status:** written and settled by Claude under the maintainer's standing permission
(2027-01-01). The maintainer hasn't read it yet.

## How a call works

- **Address:** `/slack/api/METHOD`, with GET or POST. Arguments come in the address, as a form, as `multipart/form-data`
  or as JSON. In a form, lists and objects are JSON in a text, as the official library sends them.
- **Token:** the key of a bot, or a person's own API key, as `Authorization: Bearer KEY` or as the argument `token` in the body, but not in the address, which ends up in logs. A webhook bot's
  key doesn't work: `not_allowed_token_type`. Cookies are never read. Wrong keys count towards the same limit as at `/api/v1/`.
- **Answer:** always status 200 with `ok`, and `error` if it failed, as in Slack. Only too many requests get 429 with `Retry-After`,
  which the library waits for.
- **Permissions:** a key here has no scopes. It may do what its account may do. Answers name the scopes that Slack would
  ask for in `X-Accepted-OAuth-Scopes`, and say in `X-OAuth-Scopes` that the key has all that S2 knows. `missing_scope` never comes.

## One set of rules

A method doesn't check permissions itself. It runs the same operation that `/api/v1/` has, as the same account, in the
server: `zulipapi.API.Run`. So limits, permissions, the audit log and live events are the same, and a change to one
is a change to both. Lists that our API doesn't have, such as the history with its threads, are queries of their own that go through
`readable` and `channels_for`, as all others do.

Considered and left out: **methods with SQL of their own for everything.** Two places would decide who may do what.
**A separate program that translates:** one more thing to run, and threads couldn't be saved together with their message.

## What a missing feature answers

| What | Answer |
|---|---|
| A method that we don't have | `unknown_method`, as Slack says for one that doesn't exist |
| An argument that only changes how something looks, such as `username`, `icon_emoji` or `unfurl_links` | It's done without. `response_metadata.warnings` names the argument, and the official library writes that to its log |
| Parts of blocks that we can't show, such as buttons | The rest is sent, with a warning |
| A message of which nothing is left | `no_text` |
| `reply_broadcast` | The answer goes to the thread only, with a warning |

Nothing is ever answered with `ok` if what the program asked for didn't happen.

## Differences that a program can notice

- **Topic and purpose** of a channel are both its description here. Setting either one replaces it.
- **Messages over 10,000 characters** become several. The answer has the `ts` of the first. Changing a message to such a text is `msg_too_long`.
- **`is_member`** is about the account of the token. A bot may read public channels without being in them, as here.
- **Names of channels** can have spaces and capitals here. They're given as they are, also in `name_normalized`.
- **Mentions:** `<@U…>` and `<#C…>` work in both directions. `<!channel>` and `<!here>` are `@**all**`, if the account may do that.
- **Presence of bots** isn't a thing here. Setting it is `ok` with a warning.

## Threads

The table `slack_threads` has the message in general chat, and the channel and topic of its answers. Sending with
`thread_ts` looks there while the channel is locked, so two first answers at the same time get one topic. Moving messages changes it
in the same transaction. The rules are S1's.

A scheduled answer remembers its message, and its topic is settled when it's sent. So taking it back leaves nothing behind. If the message is
gone by then, the answer goes to the topic that it would have begun. If another thread has that name by then, it gets a topic of its own. If the sender chooses another topic in the app, it goes there.

Messages are read again in one snapshot before they're shown, with the check of who may read them, so one that moves to a private channel meanwhile isn't shown.

`conversations.history` goes from topic to topic in the index instead of through all messages. So finding them depends on the number of
topics. Counting the answers to those on the page depends on how many there are. With 300,000 messages, of which 200,000 are in one topic, a whole
request takes 0.1 to 0.2 seconds.

## Files

`files.getUploadURLExternal` sets the number of a file aside and gives an address with a secret, which works once and for an hour. An account
can have 100 of them. The bytes go through the same code as uploads in the web app, with its limits. `files.completeUploadExternal`
sends a message with links to the files. Programs fetch a file from `/slack/files/…` with their key, if their account may open it.

## Steps

1. Calls, tokens, threads, messages, channels, direct messages, people and the workspace.
2. Reactions, files, search, groups, emoji and scheduled messages.

## Checks

Tests in `internal/server` call each method and compare each answer with the contract (`slackapi.Fits`). Who may not see something
gets the same answer as if it weren't there. A check in CI with the official library (MIT) shows that it accepts address, token, errors and pages.

## Found in review

- Opening a conversation needs the same permission as a first message, because guests see more of people they have a conversation with.
- Joining, leaving, inviting and removing go through operations that take the name of a channel. They refuse if the name belongs to another channel by then.

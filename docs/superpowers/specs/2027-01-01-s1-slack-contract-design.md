# S1: Slack API contract

Design for [S1](../../paths/s1-slack-contract.md), issue #36.

**Status:** written and settled by Claude under the maintainer's standing permission
(2027-01-01). The maintainer hasn't read it yet.

## What it's for

A program that was made for Slack should work with Whisperwell after a change of its address and its
token. `new WebClient(token, { slackApiUrl: 'https://chat.example.com/slack/api/' })` is all that the official
library needs. S1 says what such programs may expect. S2 to S4 build it.

## The contract

`api/slack/contract.json` has, for each method that we want to answer: its arguments, its answer, its permissions, its errors,
and where that is from. `api/slack.mjs` makes it from two MIT-licensed repositories:

- `node-slack-sdk`, for arguments and answers as they are today.
- `slack-api-specs` from 2021, for errors, and for permissions that still have their name.

What neither has is in `api/slack/choice.json`, by hand. Slack's descriptions aren't taken over, as its documentation isn't ours to copy.

## Which methods

There are no public numbers about which methods are used most. So these are the ones that usual programs can't do without: send, change and read
messages, channels, people, reactions, files, search, and who the token belongs to. 58 in all: 51 for S2, one for S3 and six for S4.

**Not planned:** administration, calls, canvases, lists, pins, bookmarks, reminders, workflows, Slack's own AI, the
old `channels.*`, `groups.*` and `im.*`, and `files.upload`, which Slack itself turned off.

## Threads and topics

Here each message in a channel has a topic, which can be empty ("general chat"). In Slack, a message stands
in the channel or answers another one.

| In Slack | Here |
|---|---|
| A message in the channel | A message in general chat |
| Answers to a message | The messages of one topic |
| The message that they answer | The first one in general chat that the topic was made for, or else the topic's first message |

So for a program:

- **Sending without `thread_ts`** writes to general chat. Where a channel doesn't allow that, it begins a topic named after
  the first words.
- **Sending with `thread_ts`** writes to the topic of that message. If the message is in general chat, its first
  answer makes a topic, named after the day and the first words as in the import from Slack. The answer begins with a link to the
  message. The server remembers which message the topic is for, also when it's renamed.
- **`conversations.history`** has the messages of general chat, and the first message of each other topic with
  `reply_count`. **`conversations.replies`** has a topic.
- People's messages here mostly are in topics, so a program sees them as threads. One that only reads `conversations.history` misses answers, as
  it does in Slack.

Considered and left out: **each message without `thread_ts` begins a topic.** A program that reports each build would fill the list
of topics. **All of a program's messages in a topic with its name:** then answers to two reports would mix.

## Identifiers

Programs keep Slack's identifiers and check how they look. Ours are made from our numbers, without a table:

| What | Looks like | From |
|---|---|---|
| Person, or the account of a bot | `U000000012` | its number |
| Bot | `B000000012` | the same number |
| Channel, also a private one | `C000000012` | its number |
| Conversation of two, or with oneself | `D000000012` | its number |
| Conversation of more | `G000000012` | its number |
| File | `F000000012` | its number |
| Group | `S000000012` | its number |
| Workspace | `T000000001` | always this |
| App | `A000000012` | its bot's number |

The digits are of base 36, in capitals. They aren't a secret, and hide nothing: who may see what is checked each time.

A message's `ts` in Slack is a time with six decimals, and is its number in the channel. Ours has the second in which the
message was sent, and the last six digits of its number: `1716370001.000123`. So it's found again without a table, sorts by
time, and stays when the message is edited.
Two messages could only have the same one with a million others between them in one second. In the same second, one may
sort wrongly when the number goes past a million. That is rare and does no harm.

If a message moves to another channel, the old channel no longer has it, and a program gets `message_not_found`.

## Checks

Tests read the contract, and `Fits` compares an answer with it, for the tests of S2 to S4. Identifiers
and times are tested both ways, also with what a program could send by mistake. That the official library accepts our answers is
for S2, as there is nothing to ask yet.

# B3: Messages from the rest of the suite

Design for [B3](../../paths/b3-suite-messages.md), issue #34.

**Status:** written and settled by Claude under the maintainer's standing permission
(2027-01-01). The maintainer hasn't read it yet.

## What is there today

Of the six apps, only Gidora can tell other programs about changes. Its webhooks have the same
shape as Jira's, and Zulip has an integration for those. Sophidora, Servidora, SalesCompel, SereneHR
and Greetwell have none, or only a roadmap item for it. So this item has two parts:

1. **Here:** read Gidora's webhooks, and Jira's with the same code.
2. **For the others:** a [page](../../integrations/README.md) that says how an app of the suite writes to a
   channel, so each can build its side. Nothing more is needed here for that: they use the format of Slack's
   incoming webhooks.

Issue #34 stays open until those apps send.

## One topic for each record

Zulip names the topic after the key and the title, such as `DEMO-1: Broken link`. When someone
changes the title, the next message starts a second topic. Here a bot remembers its last message
about a record in each channel, and goes on in the topic where that one is now. So it also follows when
people rename or resolve the topic. An address with `topic` puts everything there, as before.

The same note has the identifier of the last delivery. If the answer to it got lost and it comes again,
nothing is posted twice.

## Which events are on by default

| | `/external/gidora` | `/external/jira` |
|---|---|---|
| An issue is created or deleted | yes | yes |
| An issue changes | status, assignee, title, priority, due date | everything, as in Zulip |
| A comment is written | yes | yes |
| A comment is changed or deleted | no | yes |
| A sprint starts or is completed | yes, in a topic for the sprint | no |
| Anything else | no | no |

A channel with every small change is one that people mute. `only_events` in the address asks for
others, such as `only_events=["comment_*"]`, and then `jira:issue_updated` has every field.

## What stays out of the channel

A webhook sends what its owner can see, and that is an administrator. In a channel far more people
read. So nothing is posted about:

- comments that only some people can read (`visibility`), or that a service desk keeps to itself (`jsdPublic`)
- issues with a security level

Zulip posts both. Someone who wants them in a private channel can't have them for now. That is
the safer mistake.

## The text

As Zulip writes it. Gidora's comments are documents (Atlassian's format), which Zulip's integration
refuses. Here they become Markdown. What doesn't exist in Markdown, such as a panel, keeps its text. Names of
people become a silent mention if their profile here has the same Atlassian account ID, or if
the event has their email address.

## SereneHR

The page says what it may send: that something waits for someone, and a link. Never a name together
with a reason, a date of leave, pay, or anything else about a person.

## Checks

The comparison with a real Zulip for Jira's events. Our own tests for documents, for what isn't posted,
for topics that were renamed, resolved, moved or deleted, and for a delivery that comes twice.

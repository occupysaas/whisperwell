# I2: Import from Slack

Design for [I2](../../paths/i2-import-slack.md), issue #41.

**Status:** written and settled by Claude under the maintainer's standing permission
(2027-01-01). The maintainer hasn't read it yet.

## Two commands

```
whisperwell convert-slack EXPORT.zip FOLDER
whisperwell import-zulip FOLDER
```

The first writes what Slack's export has as a folder in the format of Zulip's export. It needs no
database. The second is the import that exists. Zulip does it the same way. So everything that the import
does already (formatting, who may read what, going on after a stop) works here too, and
people can look at what comes along before anything is in a database.

**After the review:** messages that are too long are divided. Slack uses some names for another emoji
than Zulip (`dog`, `x`, `point_up`), so there is a table of them. A file that was shared several times is fetched once.

## No key for Slack

Zulip asks for a token of Slack's API, and reads people, emoji and bots from there. Here the export is enough:

- People and their addresses are in `users.json`. Someone without an address gets one that doesn't exist, and is
  turned off. The command says how many.
- Bots and people from other workspaces that aren't in the list become people who are turned off.
- Custom emoji aren't in an export. Reactions with them are left out, and counted.

Files and pictures of people aren't in an export either, only their addresses at Slack. They are
fetched from there, unless `-no-files` is given. Only `https` addresses at `files.slack.com`,
`ca.slack-edge.com` and `avatars.slack-edge.com` are asked, and no redirect to another site is followed.

## How threads become topics

As in Zulip:

- Messages outside of threads are in the topic "imported from Slack" of their channel.
- A thread's answers are in a topic of their own, with the day and the beginning of the first message:
  `2024-05-22 Who has the keys…`. The first message stays in the main topic and ends with a link: "3 replies in …".
- In conversations there are no topics, so threads stay in their order.

Zulip makes threads optional. Here they always become topics, as that is what topics are for.

## What the command says before it starts

Which of these the export has: public channels, private channels, group conversations, direct messages. Slack
leaves out the last three on most plans. Then it says how many messages there are, and from when to when. On free plans, older
ones are missing, and the command can't know how many.

## What doesn't come along

Canvases, posts, lists, pins, bookmarks, user groups, who read what (all is read), custom emoji, and messages that say that
someone joined or left. The guide and the report say so.

## Safety

An export comes from outside. Names in the archive can't lead out of it, and its size is limited
against what a small archive can unpack to. The folder is made by the command, readable only for
whoever runs it, and has to be new.

Mentions in old messages notify nobody, because the import doesn't send notices.

## Checks

A made-up export for the tests, converted and then imported into a database. No real Slack export has been
read, and the guide says so.

# Use programs made for Slack

A program that calls Slack's Web API can talk to Whisperwell after two changes: its address and its
token. The messages, channels, people, files, reactions and search that most programs use are there: 51 methods.
Events, slash commands and buttons don't arrive yet.

## Set it up

1. In Whisperwell, make a bot under **Settings → Bots** and copy its key. That is the token. A person's own API key works too, and then
   the program acts as that person. The key of a webhook bot doesn't work.
2. Add the bot to the channels that it writes to.
3. Give the program the address `https://YOUR-SERVER/slack/api/`.

With Slack's library for Node:

```js
const slack = new WebClient(process.env.TOKEN, { slackApiUrl: 'https://chat.example.com/slack/api/' })
```

With its library for Python: `WebClient(token=…, base_url='https://chat.example.com/slack/api/')`. We test the one for Node with every change, and not the
one for Python.

Identifiers are other ones than at Slack. Where a program has `C0123ABCD` in its settings, give it the name of the channel, or the
new identifier from `conversations.list`.

## Messages and topics

Here messages have topics. A message without `thread_ts` goes to general chat, and the answers to it get a topic of their own, which is
named after the day and the first words. People can rename or move that topic, and the program's next answer follows. A program sees each topic
as a thread.

## What is different

- **What has no effect** is named in `response_metadata.warnings`: a name or picture for one message (`username`, `icon_emoji`),
  previews (`unfurl_links`), `metadata` and `reply_broadcast`. Buttons and other parts that people would click are left out.
- **A method that isn't there** answers `unknown_method`.
- **Permissions** are those of the bot's account. A key has no scopes of its own.
- **Topic and purpose** of a channel are both its description. The last one that is set stays.
- **More than 10,000 characters** become several messages. An answer has room for 8,500, because it may get a link to its message.
- **Search** knows `from:`, `in:`, `to:`, `with:` and `has:`, and no dates. It sorts by time and finds 1,000 messages at most: the newest ones, or the oldest with `sort_dir=asc`.
- **Files** go through `files.getUploadURLExternal`, as the libraries' `filesUploadV2` does. The old `files.upload` isn't there, as at Slack.
- **`auth.revoke`** ends the key. A bot then needs a new one from its owner.
- **Direct messages** can't be closed. `conversations.close` does nothing and says so in its warnings.
- **Presence** of bots doesn't exist. Setting it does nothing.

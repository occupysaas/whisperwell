# Use programs made for Slack

A program that calls Slack's Web API can talk to Whisperwell after two changes: its address and its
token. The messages, channels, people, files, reactions and search that most programs use are there: 51 methods.
It can also hear of events. Slash commands and buttons don't arrive yet.

## Set it up

1. In Whisperwell, make a bot under **Your account → Bots** and copy its key. That is the token. A person's own API key works too, and then
   the program acts as that person. The key of a webhook bot doesn't work.
2. Add the bot to the channels that it writes to.
3. Give the program the address `https://YOUR-SERVER/slack/api/`.

With Slack's library for Node:

```js
const slack = new WebClient(process.env.TOKEN, { slackApiUrl: 'https://chat.example.com/slack/api/' })
```

With its library for Python: `WebClient(token=…, base_url='https://chat.example.com/slack/api/')`. We test the one for Node with every change, and not the
one for Python.

## Events

A program can hear what happens where its bot is: messages, mentions, reactions, people who come and go, and changes to channels and
people. Under **Your account → Bots**, choose **Slack events** beside the bot and turn it on. That shows two keys, once:

- **With Socket Mode**, the program opens a connection to Whisperwell, so it can also run in a private network. Give it the app-level token,
  which begins with `xapp-`, and leave the address empty. In Slack's library for Node:

  ```js
  new SocketModeClient({ appToken, clientOptions: { slackApiUrl: 'https://chat.example.com/slack/api/' } })
  ```

  If a proxy stands before Whisperwell, it has to let WebSocket connections to `/slack/socket/` through. Each server takes up to 10
  connections of one program, and each event goes to one of them.
- **With an address**, Whisperwell sends each event there. Give the program the signing secret first, start it, and then save its
  address: it has to answer a test request (`url_verification`). The address has to begin with `https://` and be on the internet, unless
  whoever runs the server allows it with `WHISPERWELL_WEBHOOK_SITES`.

Then choose the events that the program needs. The list has all that there are; a program that needs another one doesn't hear of it.

An event that isn't confirmed within 3 seconds is sent again after a second, a minute and 5 minutes. After that it's lost, and so is everything
that waited for more than an hour. The bot's owner gets a message about it, at most once an hour. A program can get the same event twice, as at
Slack; `event_id` stays the same.

What a program hears follows the bot's permissions at the moment of sending. To get new keys, turn this off and on again.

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
- **Changed messages** come without their old text. A text that changes in the same step as the topic isn't announced, and neither is a whole topic
  that is deleted.
- **Permissions** are those of the bot's account. A key has no scopes of its own.
- **Topic and purpose** of a channel are both its description. The last one that is set stays.
- **More than 10,000 characters** become several messages. An answer has room for 8,500, because it may get a link to its message.
- **Search** knows `from:`, `in:`, `to:`, `with:` and `has:`, and no dates. It sorts by time and finds 1,000 messages at most: the newest ones, or the oldest with `sort_dir=asc`.
- **Files** go through `files.getUploadURLExternal`, as the libraries' `filesUploadV2` does. The old `files.upload` isn't there, as at Slack.
- **`auth.revoke`** ends the key. A bot then needs a new one from its owner.
- **Direct messages** can't be closed. `conversations.close` does nothing and says so in its warnings.
- **Presence** of bots doesn't exist. Setting it does nothing.

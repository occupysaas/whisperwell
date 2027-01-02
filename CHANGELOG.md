# Changelog

Each release has a part here, headed with its version. It becomes the start of the
release's text.

## 0.1.0

What is new since the preview, `0.1.0-rc.1`:

- Search messages by words, place, person, and whether they have links, images or files.
  Choose the magnifying glass at the top, or press `/`.
- Move messages, or a whole topic, to another topic or channel, and mark topics as resolved.
- Administrators can delete a whole topic, in the menu at its top.
- Notifications in the browser, with a sound, for what is meant for you. Turn them on in the inbox, and choose what to be told about in Your account.
- Emails about messages that you missed while you were away, if your server can send email.
  You choose which ones and how soon, and each email has a link that turns them off.
- Answer such an email, and it's written in the conversation. The server needs a mailbox for
  that: see `WHISPERWELL_REPLY_ADDRESS` in `whisperwell help`.
- Read, answer and get around with the keyboard, with Zulip's main keys. `?` shows them all,
  and they can be turned off. Screen readers hear what others write in the open conversation.
- Polls: ask a question, and everyone in the conversation can vote and add options. Choose the
  bars below the text field, or write `/poll`.
- Uploaded pictures are shown in messages. Choose one to see it large.
- Choose a picture of yourself in Your account. It stands beside your messages.
- Say what you're doing: a short text, an emoji or both, with **Set a status** in the menu of
  your account.
- A line above the text field says who is typing. You choose whether others see it of you.
- Whoever turned off **Show others which messages you have read** is no longer named to programs
  that ask who read a message. The preview did it all the same.
- Choose a name to see someone's profile, and a green dot shows who is online.
- Hide someone's messages from their profile. They aren't told, and you can show a message or
  all of them again.
- Administrators can set up fields for people's profiles, such as a phone number or a team, in
  Administration > Profile fields.
- Messages from other tools: GitHub, and everything that can send to Slack's incoming webhooks.
  Addresses made for Zulip need only another host and key.
- Bots for programs, with their own keys: in Your account > Bots, and for administrators in
  Administration > Bots. Administration > Permissions says who can create them. A mark beside
  the name says that a message is from a bot.
- [Move from Zulip 13](docs/import-from-zulip.md) with everything that people wrote, into an empty
  server: `whisperwell import-zulip`.
- An invitation link for several people also works with a sign-in service, without passwords
  or email.
- Formulas: write LaTeX between `$$` and `$$`, or below a line with ```` ```math ````.
- Words to watch for: be notified when someone writes one of them.
- Owners can have old messages deleted by themselves, after a number of days: in Administration >
  Messages, and for each channel in its settings. A new rule that deletes more waits for a day.
- Administration > History shows what was changed in the last 180 days, when and by whom: people,
  groups, channels, permissions and settings, and that messages were deleted, without their text.
- Administrators can export the server's data in Administration > Export, into a file that another
  Whisperwell can import: the public channels, and what people can read who agreed in Your account.
  Whoever runs the server can export everything with `whisperwell export FILE`. See
  [Moving to another Whisperwell](docs/moving.md).
- Guests no longer get the organization's permissions to delete any message and to move messages to
  other channels when they are in a group that has them. A channel can still give them these.
- Send a message later, and have yourself reminded of one. Choose the clock beside **Send**, or **Remind me later** in a
  message's menu.
- What you began to write is there on all your devices.
- Previews of linked pages, if an administrator turns them on. The server opens the page for that, so links that work
  only once get used up.
- Bots can [answer from another server](docs/outgoing-webhooks.md), and have a command such as `/weather`.
- [Messages from Gidora and Jira](docs/integrations/README.md). Never tried with a real one of either.
- [Move from Slack](docs/import-from-slack.md) into an empty server, with what Slack's export has. Never tried with
  a real export.
- [Programs made for Slack](docs/slack-programs.md) can read and write here, hear what happens, and ask with buttons and
  forms. Tried only with Slack's libraries for Node, among them Bolt.
- A mention inside a quote no longer notifies anybody when hidden characters stand before it.
- A [security review](docs/security/review-0.1.0.md) by AI found four problems, which are fixed. It didn't
  cover the seven points above from sending later to programs made for Slack. No person has reviewed the code yet.

**Before you upgrade** from 0.1.0-rc.1, [copy the data](README.md#upgrade). Who signs in through a provider has to
sign in once more.

**Not ready for production.** [Known gaps](docs/known-gaps.md) says what is missing and what nobody has tried.

## 0.1.0-rc.1

A preview, to try the app and tell us what you think of it. Use made-up conversations:
its security review is still to come, and we have not tried to upgrade a server from it yet.

**What you can do**

- Read and write in channels, topics and direct messages, with mentions, emoji, files and
  reactions, and edit or delete what you wrote.
- Make channels, join them, choose who is in them and who can write there.
- Invite people, by email or with a link, and let them sign in with a password or your
  sign-in service.
- Manage people, groups and permissions.
- Use the app in 31 languages, light or dark, on a computer or in a phone's browser. AI
  translated the texts, and no person has checked them yet.
- Connect programs that were written for Zulip 13.5, as far as
  [these pages](docs/compat/coverage.md) say.

**What is missing**

- Search, notifications, and moving messages to another topic.
- Profile pictures, and showing in the app who is online.
- Imports from Zulip and Slack, and bots.

[Tell us](https://github.com/occupysaas/whisperwell/issues/new?template=suggestion.yml) what is hard to find, what surprised you, and what you missed.

# Known gaps in 0.1.0

**0.1.0 isn't ready for production.** Use made-up conversations.

What you may miss, and what we haven't tried. The [roadmap](paths/README.md) says what is planned. Where programs get
another answer than from Zulip is in [decisions](compat/decisions.md).

## Not there yet

- **Phones:** there is no app of our own, and nobody has tried Zulip's with our server. The web app works in a phone's
  browser, but a phone gets no notifications while it's closed.
- **Desktop:** only the web app, in a browser.
- **Voice and video calls.**
- **Slack:** [the import](import-from-slack.md) takes what Slack's own export has, was never tried with a real one, and leaves out
  custom emoji. [Programs made for Slack's Web API](slack-programs.md) work with 55 methods and were only tried with Slack's libraries for Node.
  They can hear of [18 kinds of events](slack-programs.md#events). They can show buttons and forms, which Zulip's phone app doesn't have. Slash commands and apps from Slack's own directory don't work.
- **Messages that repeat,** such as one for each Monday.
- **Previews of links** while you write, and hiding one. An administrator has to turn previews on, and pages that need
  signing in have none.
- **Bots that hear every message** of a channel at an address of theirs. [They get those that mention them](outgoing-webhooks.md)
  or begin with their command, and can ask for all others through the API.
- **Webhooks** other than GitHub's, Jira's, Gidora's and Slack's format. Signatures aren't checked, so keep the address secret.
- **Other apps of the suite:** only Gidora can send messages so far ([guide](integrations/README.md)). Comments that only some people can read there never arrive, not even in a private channel.

## Good to know

- **Deleting is final,** also by rules for old messages. Only copies of the database and earlier exports still have them. An export can be
  downloaded for 7 days, unless an administrator deletes it before.
- **Moving from Zulip** works from version 13, and only into an empty server.
- **Pictures** from before previews were added have none, nor do very large pictures, animated WebP, AVIF, HEIC and TIFF.
- **Search** finds words by their beginning, not by what is inside them, and stops after five seconds.
- **Answers by email** leave files out, and have to come from the address of the account within 60 days. The server
  needs a mailbox with a password for them.
- **A file that is still uploading** when your session ends has to be added again.
- **A refused invitation email** is only in the server's log.
- **Administration > History** shows some settings by their technical name.
- **How formulas look** depends on the fonts of the computer.

## Not tried

- A real team, and a server with many people at once.
- A security test by a person. AI hasn't reviewed the security of the newest features either. [What AI found and didn't look at](security/review-0.1.0.md) is written down.
- Screen readers, with a person who uses one. Real phones, for signing in.
- Email and answers with a real mail provider.
- Our exports in a real Zulip.
- **The texts in the 31 languages:** AI wrote and checked them, and no one who speaks the language. Please tell us what
  sounds wrong.

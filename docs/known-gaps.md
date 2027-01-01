# Known gaps in 0.1.0

**0.1.0 isn't ready for production.** Use made-up conversations.

What you may miss, and what we haven't tried. The [roadmap](paths/README.md) says what is planned. Where programs get
another answer than from Zulip is in [decisions](compat/decisions.md).

## Not there yet

- **Phones:** there is no app of our own, and nobody has tried Zulip's with our server. The web app works in a phone's
  browser, but a phone gets no notifications while it's closed.
- **Desktop:** only the web app, in a browser.
- **Voice and video calls.**
- **Slack:** no import, and programs made for Slack's API don't work. Only its incoming webhooks do.
- **Writing later:** no scheduled messages or reminders, and a draft stays in the browser where you wrote it,
  for 30 days and up to 100 of them. Signing out deletes drafts.
- **Deleting a whole topic** at once. Messages can be deleted one by one.
- **Previews of links** to other sites, and showing who is typing.
- **Bots that are told of messages** at an address of theirs. They can ask for messages through the API.
- **Webhooks** other than GitHub's and Slack's format. GitHub's signature isn't checked, so keep the address secret.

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
- A security test by a person. [What AI found and didn't look at](security/review-0.1.0.md) is written down.
- Screen readers, with a person who uses one. Real phones, for signing in.
- Email and answers with a real mail provider.
- Our exports in a real Zulip.
- **The texts in the 31 languages:** AI wrote and checked them, and no one who speaks the language. Please tell us what
  sounds wrong.

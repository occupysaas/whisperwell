# S4: Slack's buttons and forms

Design for [S4](../../paths/s4-slack-blocks.md), issue #39.

**Status:** written and settled by Claude under the maintainer's standing permission (2027-01-02). The maintainer hasn't read it yet.

## Intent

A program made for Slack can ask for a decision in a message ("Approve", "Reject", a list to choose from), open a form, and get the answer. It should look like
Whisperwell, and work with a keyboard, a screen reader and from right to left. It doesn't have to look like Slack.

**Not part of this:** slash commands. The brief names only messages with blocks, buttons and forms. A bot that answers from another server already has a
[command](../../outgoing-webhooks.md). S3's design said that commands belong here, which was wrong.

## How a message with blocks is kept

| Choice | |
|---|---|
| Only the blocks, and show them everywhere | Search, email, notifications, exports and Zulip's apps would all need to understand them |
| Only text, with the buttons below it | In a list with a button for each line, nobody would know which button is for what |
| **The text as now, and beside it the parts in their order** (chosen) | Everything else goes on working with the text. Only our message view reads the parts |

`messages.content` stays what it is today. A new table `message_parts` has the parts of a message that has something to click: a piece of text, rendered by the same renderer as messages,
or a row of controls. The order is that of the blocks, and a control beside a section stands right after its text. Messages without controls get no row.

- `chat.update` replaces the parts with the text. Without `blocks`, they go, as in Slack.
- Any other change of the text removes them too, as they would say something else than the text. Moving a topic doesn't. They go with the message.
- A message with parts can't be divided, so a text that is too long for one message is refused.
- Messages with files and scheduled messages have no parts. A warning says so.
- The value of a button is only for its program, so readers don't get it.
- Limits are Slack's: 50 blocks in a message and 100 in a form. What is above that is refused with `invalid_blocks`.

**Controls:** buttons, lists (of fixed choices, people, channels, or from the program), several choices, checkboxes, radio buttons, the overflow menu, date, time, and in forms also text, number, email and address fields.
Each `action_id` and `block_id` is checked as Slack does. Kinds that we don't know are named in the warnings, as now. A confirmation (`confirm`) is shown in our dialog.

## The phone app (the decision that the brief asks for)

Zulip's app doesn't know these controls. It shows the text, and a button that only opens an address is a link in that text. Other buttons aren't there, and the guide says so. An app of our own
([P2](../../paths/p2-own-phone-apps.md)) gets the parts from the same operation as the web app.

## What happens on a click

1. The web app sends the message, `block_id`, `action_id` and value to our own operation. The server takes the control from the saved parts, never from the request, and checks that the value is one of its
   choices. Whoever can read the message can click, as in Slack. In an archived channel nobody can.
2. The program gets `block_actions` at the address or over the connection of S3, which has the signing and the rules for addresses already. By web request it's a form with the field `payload`, as Slack's libraries expect.
3. The program has 3 seconds. Nobody waits longer in front of a button, so there's **no second try**, unlike with events. The person reads that the program didn't answer.

The request can arrive at one server while the program's connection is at another. So for a connection, a click is a row in a table of its own, `slack_asks`, and the first server waits for the answer there. Clicks don't wait for events, not even for one that the program is still busy with. By web request, the server that got the click sends it itself.

If the bot listens for nothing, a click says so. The controls aren't turned off before, as the page would have to follow each change of the bot's settings.

A bot can change and delete its message with controls after the usual time limits, and also later when the controls are gone: an approval can come after days, and the message has to show it. Nobody else gets more time.

**What the program learns:** who clicked (number and name), where, the message, and the value. No email address. That is what it can already ask for with its key.

- `trigger_id` opens one form, within 3 seconds of the click. We give it 10, because an answer over a slow line counts from when the person clicked.
- `response_url` takes up to 5 answers within 30 minutes. It can change or delete the message or say something to the person. It's a secret address, saved as a hash and left out of logs.

## Forms

`views.open`, `views.push` and `views.update` work, with up to three on top of each other. A form opens in our dialog, in the window where the click was made, and nowhere else. If that window is gone, nobody sees the form, and the program isn't told: the server doesn't know which windows are open.

- Above each form stands **the name of the bot**, which the program can't change, so that nobody takes it for a question by Whisperwell. Password fields don't exist in Slack either.
- Sending asks the program (`view_submission`). It can close, change or add a form, or name errors, which stand at their fields.
- `view_closed` is sent if the program wants it. Lists that come from the program (`block_suggestion`) ask it after a short pause in typing. The server remembers what the program offered, and takes only that.
- Views are kept for a day, then removed.

## Messages for one person

`chat.postEphemeral` and answers to `response_url` can be for one person only. As in Slack, they aren't saved: they appear in the open windows of that person, marked "Only you can see this", and are gone after a reload. If no window
is open, nobody sees it. They have no buttons, since there's no saved message to check a click against, and a warning says so. The server
keeps them for an hour, only to deliver them. They never count as unread and aren't searched or exported.

## Left out

- **The Home tab** (`views.publish`): there's no page for a bot. It answers `unknown_method`, as what isn't there does.
- **`chat.unfurl`**: our previews don't come from programs.
- Workflows, files in forms, formatted text fields, tables, charts, cards and video.
- Buttons of very old attachments (`attachments.actions`), which Slack advises against. They're named in the warnings.
- Imported messages from Slack keep only their text: the program behind the buttons isn't here.

## Checks

- Tests for each control, wrong and made-up values, people who can't read the message, a program that is slow, gone or answers with nonsense, two servers, each answer to a form, and addresses that are used up.
- Browser tests with a program that we write: a decision in a message, a form with an error, with keyboard only, from right to left, and on a small window.
- Slack's library for Node, unchanged, in CI: a button over the connection, which opens a form, and its answer.
- A small program made with Bolt (`@slack/bolt`, MIT), Slack's framework for such programs, unchanged, in CI. The maintainer allowed this on 2027-01-01. It's only installed there: we don't read or adapt its code.

## Steps

1. Parts of messages: reading, checking, saving, showing.
2. Clicks, and answers to `response_url`.
3. Forms.
4. Messages for one person, guide, check with Slack's library.

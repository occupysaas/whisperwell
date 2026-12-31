# W5: Keyboard and screen readers

Issue: [#26](https://github.com/occupysaas/whisperwell/issues/26). Settled by Claude on the maintainer's standing word to go on with its own recommendations.

## Why

Someone who can't or doesn't want to use a mouse should be able to read, answer and get around. People who come from Zulip know its keys. Today there are `/` and `Ctrl+K`, and a message can only be reached by tabbing through every link and button before it.

## Goals

- Zulip's main keys, for what we have.
- A clear order for screen readers, and new messages that are announced without interrupting.
- A list of the keys in the app.

**Not goals:** choosing one's own keys, and keys for what doesn't exist yet (drafts, starred messages, statuses, profile cards).

## Approaches

**How a message is chosen.** Zulip draws a blue box around a message, apart from the browser's focus. Screen readers don't know about it. Making the list a `feed` would tell them, but it may contain nothing except messages, and ours has headings for topics and days. So the chosen message has the browser's own focus. Screen readers read it, `Tab` goes on to its links and buttons, and nothing new has to be kept in step.

**Where keys are handled.** One list says which keys there are, what they do and their names. The app listens in one place. A view says what it can do while it's open. The dialog with all keys comes from the same list, so it can't become outdated.

## Keys

| Key | What it does |
|---|---|
| `J` or `↓`, `K` or `↑` | next and previous message. In a message longer than the window, scrolls first |
| `G` or `End` | newest message |
| `R` or `Enter` | write in this conversation. In a whole channel, in the message's topic |
| `>` | quote |
| `E`, `M`, `:`, `+` | edit, move, react, thumbs up |
| `I` | the message's menu |
| `S` | from a topic to its channel, and from a message there to its topic |
| `Shift+M` | mute the topic, or stop that |
| `C`, `X` | new message |
| `N`, `P` | next unread topic, next unread direct conversation |
| `Shift+I` | inbox |
| `/`, `Ctrl+K` | search, go to a conversation |
| `?` | the list of keys |
| `Esc` in the box for writing | back to the messages. The draft stays |

- **Never while writing,** in a menu, or in a dialog, and never together with `Ctrl`, `Alt` or `⌘` unless the list says so. `Enter` on a link or button does what the link or button does.
- **Other keyboards:** on one with Greek or Cyrillic letters, for example, the key in the place of `J` counts.
- **Where it goes on:** at the message in the address, such as after `S`, then at what is new, then at the end of the screen. When the chosen message is deleted, the next one is chosen.
- **They can be turned off** in Your account > Preferences, on each device. WCAG 2.1.4 asks for it: someone who dictates would set off many of them by speaking. `Ctrl+K` stays.
- The list also opens from the account menu, for those who don't know `?`.

## Screen readers

- A message is an article, named by its sender and time and described by its text, so that it's read when it's chosen.
- **How often new messages are announced** (the open decision): only those of others in the open conversation, while the window is in front. The first one at once, with its sender and the beginning of its text. For ten seconds after that they are collected, and then it says how many came. In a whole channel, it also names the topic. It waits until the screen reader has finished speaking (`polite`). What a spoiler hides isn't read out.
- Other conversations are not announced: the notifications of N1 do that, for those who want them.

## Tests

- Unit: which key means what, also on another keyboard, while writing and when turned off; what is announced and when.
- Browser: reading, answering, quoting, editing and getting around with the keyboard only; the dialog; turning the keys off; axe on the new dialog.
- By hand, not done: a real screen reader. The pull request says so.

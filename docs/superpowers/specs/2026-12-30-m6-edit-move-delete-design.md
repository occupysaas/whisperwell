# M6: Edit, move and delete

Item: [M6](../../paths/m6-edit-move-delete.md). Settled by Claude on the maintainer's standing instruction, not read by them yet.

## Two parts

1. **Edit and delete**: change the text of one's own message, its history, delete. People who try the app miss these first.
2. **Move**: other topics and channels, resolved topics, the bot's notes about them.

The web app gets a menu on each message for both, after [W2](2026-12-30-w2-compose-design.md) brings the box to write in.

## Who may

As in Zulip, with its starting values, and an owner or administrator can change them:

- **Edit**: only the sender, for 10 minutes. `allow_message_editing` and `message_content_edit_limit_seconds`. Nobody changes the words of someone else, whatever their role.
- **Delete**: administrators any message that they can read (`can_delete_any_message_group`), everyone their own and those of their bots for 10 minutes (`can_delete_own_message_group`, `message_content_delete_limit_seconds`). A channel can give both to more people.
- **Move**, which answers the item's open question: everyone between topics for a week, members between channels for a week, moderators always. A channel can give both to more people.
- Whoever can't read a message can't change it either, and gets the same answer as for one that doesn't exist. Nothing changes in an archived channel.

## Rules

- An edit is made like a new message: the same formatting, the same checks of mentions, the same claim of files. A file that no message links to any more is given back in `detached_uploads`, and stays with its owner.
- Someone mentioned by an edit gets the mark, someone no longer mentioned loses it. Read stays read.
- `prev_content_sha256` keeps two windows from overwriting each other.
- **History** keeps the text, topic and channel before each change, who changed it and when. `message_edit_history_visibility_policy` says who sees what: all, only moves, nothing. Whoever can read the message can read its history. After a move that means the history from before the move too, as in Zulip.
- **Deleting is final.** The message, its history, reactions, stars and marks go in one transaction. There is no bin, because people expect that what they delete is gone; a backup is the way back. The audit log says who deleted a message, whose it was and where, without its text. A file that nothing else links to can only be opened by its owner from then on.
- Live events go to those who could read the message. For a deleted one that is decided before it goes.
- Whoever loads messages while one changes sees the old or the new, never a mixture. A new message that is deleted before a program heard of it is left out.

## Not here

Deleting everything of someone who is deactivated, messages that delete themselves (D1), restoring (D1), undo.

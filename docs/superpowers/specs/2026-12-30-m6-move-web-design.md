# M6, part 3: Moving and resolving in the web app

Item: [M6](../../paths/m6-edit-move-delete.md). Uses what [part 2](2026-12-30-m6-move-design.md) built on the server. Settled by Claude on the maintainer's standing instruction, not read by them yet.

## Moving

A message's menu gets **Move**, after Edit, for whoever may. One dialog for everything:

- **Channel**: those that the person is in and that aren't archived. Only for someone who may move out of this channel.
- **Topic**: filled in with the present one, with the topics of the chosen channel as suggestions. Only for someone who may rename topics here, in either channel.
- **Which messages**: only this one, this one and all later ones in the topic, or the whole topic. The first is chosen. The menu of a topic opens the same dialog with the whole topic chosen, and without this question.
- **Leave a note in the new topic** (on) and **in the old topic** (off), as in Zulip.

Move stays off until the channel or topic is another. The dialog closes when the server says yes. If it says no, the dialog stays, with the reason in our own words: too late, only the newest so many of the topic, not allowed there, or the connection.

## Resolving

The header of an open topic gets a button with a check mark, **Mark as resolved** or **Mark as unresolved**, and a menu with **Move topic**. A topic without a name has no such button. Resolving always takes the whole topic, and asks nothing, since a second click undoes it.

A resolved topic keeps its `✔ ` in lists, as in Zulip.

## What everyone sees

- A message that leaves the open conversation goes from it, one that comes appears in its place by its number, without a jump in what someone reads.
- **When the open topic moves as a whole**, the page goes along, for everybody who has it open, in place of the old address and with what they are writing. The place on the page stays.
- Counts of unread messages and the lists of topics follow at once.
- A message that was only moved says **Moved** where an edited one says **Edited**. With both, it says Edited. Resolving shows neither.
- Someone who loses a message through a move sees it go, as with a deleted one.

## Settings

- Administration > Permissions: who may move messages between topics, between channels, and resolve topics.
- Administration > Messages: how long people can move messages in a channel, and between channels, with the same choices as for editing, and a week as the start.
- A channel's own permissions: moving out of it, moving within it, resolving in it, next to those for deleting.

## Not here

Choosing several messages at once, moving to a direct message, a list of only the resolved topics.

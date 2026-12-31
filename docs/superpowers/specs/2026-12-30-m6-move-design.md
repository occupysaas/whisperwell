# M6, part 2: Move messages and resolve topics

Item: [M6](../../paths/m6-edit-move-delete.md). Follows [part 1](2026-12-30-m6-edit-move-delete-design.md), which says who may. Settled by Claude on the maintainer's standing instruction, not read by them yet.

## What it does

`PATCH /messages/{message_id}` takes `topic`, `stream_id`, `propagate_mode` and the two `send_notification_to_…_thread`, with Zulip's checks, refusals and answers.

- **How many:** this message, it and the later ones of its topic, or the whole topic. Only messages that the person can read are moved. Someone who can't read all of them moves only theirs.
- **Resolving** is a new topic name that begins with `✔ `, as in Zulip, with the permission `can_resolve_topics_group` and without a time limit. A topic without a name can't be resolved.
- **Text and channel** can't change together. Text and topic can.
- **Time limits** are a week in a channel and between channels, for everyone but moderators. With several messages, Zulip's rule for the oldest ones holds.
- The person needs the right to move out of the old channel, and to send to the new channel and topic.

## Who can read a moved message

The rules of the new channel hold from then on, by the time the message arrived there (`arrival`), which the database has kept since M1. Nobody gets to read a message through a move who couldn't read a new one sent there at that moment. Whoever loses it hears `delete_message`. The others hear `update_message`. Stars, reactions and what was read stay with those who can still read it. Whoever gets a message that they never had sees it as read, as in Zulip.

## In one transaction

- The channels are locked in the order of their numbers, then the messages in the order of theirs, so that two moves, or a move and a new message, can't block each other for good.
- Each message keeps a row of history with its old channel and topic. `message_edit_history_visibility_policy` `moves` shows those rows without any text.
- The search index has a message's channel and topic, so moved messages are indexed again.
- Followed and muted topics go along when a whole topic moves, by Zulip's rules for merging. Messages that the mover can't see count here: if some stay behind, the old topic keeps its followers.
- Notification Bot writes to the old and the new topic, as asked, and about resolving. `resolved_topic_notice_auto_read_policy` decides for whom that is already read.
- One move becomes one `update_message` with all its messages.
- Files follow: whoever can read the message can open them.

## Limits

A move changes all its messages at once, or none. Nobody can write in its channels meanwhile, so who may read and who has read is worked out for everyone together, not person by person: 2,000 messages among 1,000 people take about a second. The number of messages in a channel per day stays where they were sent.

## Not here

The web app's part comes in its own pull request.

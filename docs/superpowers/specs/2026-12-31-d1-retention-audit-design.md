# D1: Keeping, exporting and auditing

Item: [D1](../../paths/d1-retention-audit.md). Settled by Claude on the maintainer's standing instruction, not read by them yet.

Three parts, each with its own pull request: deleting old messages, the log of what administrators changed, and exports.

## 1. Deleting old messages

**As in Zulip:** the organization keeps messages forever or for a number of days, and each channel follows that or has its own number, or keeps them forever. Only owners change either. Direct messages follow the organization. A message counts from when it was sent. Starred ones go too. Files go with their last message.

**Different: a day to think.** Zulip moves messages to an archive for 30 days, from which someone with access to the server can bring them back. Here deleting is final everywhere (M6), and a second place with everyone's deleted messages is what people don't expect. But a wrong number would delete years at once. So a rule that deletes more than before starts a day after it was set, and the settings say from when. Until then an owner can take it back. A rule that deletes less counts at once.

**Before saving,** the app says how many messages the rule would delete now. That is a question of its own to the server, for owners only, and gives only the number.

**How:** once an hour, in batches of 500, each a transaction of its own, oldest first. Two servers on one database don't work at the same time. Open apps get Zulip's event for each batch and place, so the messages vanish there. What is unread, search and counts follow, as for one message.

**In the log:** who changed the rule. Not each message that it deletes.

**In the import:** Zulip's rules come along now, and start a day after the import.

**In the API:** `message_retention_days` for channels and the organization with Zulip's special values (`"realm_default"`, `"unlimited"`), and in the state and events.

## 2. The log

Administrators' changes are in `audit_entries` since the first version, for 180 days. What is missing is a page.

- **Administration > History**, for administrators and owners: who, what, when, from the newest on. It can be narrowed to one kind of change and to one person.
- Changes to messages say that one was deleted, by whom and where, never what was in it. Names of private channels that the reader isn't in are shown, as administrators see them in Zulip too.
- It can't be changed or deleted, also not by owners.
- Zulip has no API for its log, so this is our own: `GET /whisperwell/1/history`.

## 3. Exports

**Who may export private messages, and who is told.** An administrator who can quietly read everybody's direct messages is the worst that could happen here. So:

| | Who | What |
|---|---|---|
| Public | Administrators, in the app | People, public channels and their messages |
| With consent | Administrators, in the app | Also what people can read who agreed, in Your account, as in Zulip. Nobody has agreed in the beginning |
| Everything | Whoever runs the server, with `whisperwell export` | All of it. They can read the database anyway |

Each export from the app is in the log, and all administrators and owners get a message from the server's bot. The file can be downloaded only by administrators, and is deleted after 7 days.

**Which format: that of Zulip 13.** Then our own import reads it, so an organization can move from one Whisperwell to another, and nobody is locked in. It's also the best test: export, import, and compare what everyone sees.

Approaches that lost: a format of our own needs a second import, and a copy of the database (which the README describes) can't leave anything out.

## Tests

- Rules for a channel and the organization, each special value, who may change them, and the day of waiting.
- What everyone sees after a batch is the same as after deleting the messages one by one.
- Stopping in the middle, and two servers at once.
- The log's page shows no text of a message, no address and no secret.
- An export and an import give everyone the same; without consent none of someone's private messages are anywhere in the files.

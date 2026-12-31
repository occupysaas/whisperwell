# I1: Import from Zulip

Item: [I1](../../paths/i1-import-zulip.md). Settled by Claude on the maintainer's standing instruction, not read by them yet.

An organization that has a Zulip server moves to Whisperwell with everything that people wrote, and finds it as it was: the same places, the same access, the same unread messages, and links that still work.

## How someone does it

1. On the Zulip server: `./manage.py export --deactivate-realm`, which makes a `.tar.gz`. Unpack it. The command takes only a folder, so it never has to guard against paths inside an archive.
2. On the new server, with Whisperwell stopped: `whisperwell import-zulip FOLDER`. It asks for a password for the first owner, because an export has no passwords.
3. It says what it does, and in the end compares the counts of the export with those in the database, and lists what it left out.
4. Start Whisperwell. The others sign in through a provider, or with a link for a new password.

## Decisions

**Which Zulip versions: 13.** Older servers upgrade first, which Zulip makes easy and needs for its own imports too. Each version has other fields, and guessing at them could show a message to the wrong people. The version is in `migration_status.json`; any other is refused before something is written.

**Only into an empty server.** So all numbers stay the same: of people, channels, messages and conversations. That keeps every link in every message, and in other places on the internet, once the old address leads to the new server. Merging into a server that is in use would change them, and nobody has asked for it. Groups are the exception, because our system groups have numbers of their own and nothing links to a group by its number.

**With the server stopped.** The command stops if something else is connected to the database, as a running server always is. A server refuses to start while an import isn't finished.

**Approaches to writing.**

| | For | Against |
|---|---|---|
| Through our own API, as the demo does | Every rule applies | Each message as a request: days for a large server. It would notify people and give new numbers and times |
| Inserting with our triggers on | The database keeps its own rules | Each message locks, counts and writes an event for everybody |
| **Copying, and working out what follows from it** | Minutes, no events or emails | What triggers keep has to be made here too, so tests compare the two |

The third. Triggers are turned off inside each transaction, which others never see. Foreign keys and checks stay on.

**Stopping and going on.** The import is a list of steps: people and channels, each file of messages, each upload, then unread messages. Each step is one transaction that also notes that it is done. The same command goes on after the last one. A fingerprint of the export makes sure that it's the same. There is no undo: whoever wants to begin again empties the database.

## What people may read

This matters most. A mistake shows private messages.

- **Conversations, public channels, and private ones with a shared history** follow from who is in them.
- **Private channels without a shared history:** in Zulip someone may read a message there if they have a row for it in `zerver_usermessage`. We keep times, from one message to another. They are made from those rows, one time for each run of messages without a gap, so nobody gets a message that they couldn't read in Zulip. Rows that are marked `historical` count only in these channels, because Zulip looks only for a row there.
- **People who were away for weeks** (`long_term_idle`) have no rows for what came since, and Zulip adds them when they come back. For those, the log of joining and leaving says what they got after `last_active_message_id`.
- In the end a check counts, for these channels, the messages that each person may read here and the rows in the export. If someone may read more, the import fails.

## Unread messages and flags

- Unread is what has a row without the flag `read`, in a place where the person still is. Everything else is read. From that come our ranges.
- Starred, collapsed and the mentions are copied. `has_alert_word` is copied too, because it says what the words were when the message came.

## Texts

Texts are formatted again with our own code. Zulip's HTML isn't copied: it names addresses that don't exist here, and a changed export could bring in anything. One thing is taken from it: whom or what a mention or a link to a channel meant, because a name can belong to someone else by now. A name that Zulip didn't link stays text. To-do lists, which we don't have, are shown as text.

What a browser would follow or draw, such as links in profiles and colors, is checked as if someone had typed it.

Earlier versions of messages come along, with who changed them and when.

## What comes along

| | |
|---|---|
| People | Name, address and who sees it, role, language, time zone, settings, picture, status, profile, muted people, alert words. Whether the account is on. Addresses count as confirmed |
| Bots | General and webhook ones. They need new keys. Others come along turned off |
| Groups | With members, groups inside and permissions |
| Channels | With folders, defaults, permissions, who is in them, and how each has set them up; topics that people follow or mute |
| Messages | With reactions, polls, edits, flags and files |
| Organization | Permissions, limits for editing, settings for new people, linkifiers, emoji, profile fields |

**Left out, and listed at the end with their number:** scheduled messages and saved snippets (not built here yet), invitations, passwords and keys (not in the export), how long messages are kept (D1), playgrounds, analytics, and Zulip's log of changes. Our own history of changes begins with the import.

**Exports with consent, and public ones,** have only part of the messages, and people who didn't agree have accounts that are off. They work the same way.

## If something is wrong with an export

Unknown fields are ignored. A missing field, an unknown kind of place, or a number that leads nowhere stops the step with the file, the table and the number, and never with a text or an address. Paths of files must stay inside the folder. Texts that are too long for us are cut, and counted.

## Tests

- An export of a real Zulip 13.5 with made-up people, and what each of them gets from that server for messages, unread messages, channels and flags. After the import, the same requests here must give the same. Zulip's welcome messages are taken out of it.
- The tables that triggers fill: a server filled through the API and the same content imported must agree.
- Stopping after each step and going on gives the same as doing it at once.
- A changed export: paths that leave the folder, numbers that lead nowhere, another version, a second export.
- One large made-up export (a million messages), by hand, for time and memory.

## In order

1. The command, the lock, people, groups, channels and settings.
2. Messages, access, flags and unread messages, with the comparison.
3. Files, pictures and emoji, the counts, and a page about moving.

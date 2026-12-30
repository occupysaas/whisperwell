# M1: Channels and subscriptions

Design for [M1](../../paths/m1-channels.md), issue [#11](https://github.com/occupysaas/whisperwell/issues/11).
The maintainer asked for work to go on with the recommended choices on 2026-12-30. The last section lists the ones to look at.

Codex reviewed the first draft against Zulip's code and ours. Its ten findings are answered here.

## Intent

Messages need a place, and that place decides who reads them. M1 builds the 20 operations that the contract gives
it: channels, who is in them, folders, default channels and each person's own settings for a channel. The rule for who sees a channel
is the part that must be right: A1, messages, search, files and live events all ask it.

## Approaches

| | How | Trade-off |
|---|---|---|
| **1. The rule as one query in the database** (chosen) | A function gives every channel that a person knows of, and whether they may read it. One channel is the same query with a number | A list and a single channel can't disagree. The rule is in SQL and not in Go |
| 2. The rule in Go, as in Zulip | Zulip has it four times: for one channel, for lists, for subscribers and for events | Each copy is a place for a mistake, and several of Zulip's notices were that |
| 3. A table of who may read what, kept up to date | Fast to read | One missed update gives someone access silently. U1 decided against it for groups for the same reason |

## Who sees a channel, and who reads it

Two levels, as in Zulip. **Know:** its name, description, settings and who is in it. **Open:** may join it, and read it as far as its
history allows.

| Who | Public | Private |
|---|---|---|
| In the channel, guests too | open | open |
| Guest who isn't in it | nothing | nothing |
| May join it, or add people to it (by the channel's settings) | open | open |
| May administer it (by the channel's setting) | open | know |
| Owner or administrator | open | know |
| Another member or moderator | open | nothing |

- **Someone who may not know of a channel gets the same answer as for one that doesn't exist**, "Invalid channel ID", wherever
  a channel is named by its number. A name can't be hidden completely: names are unique, so trying to create one shows that it is taken. Zulip has the same.
- Someone who left a private channel is like anyone else who isn't in it.
- An archived channel keeps the rule, but only the operations that Zulip allows for archived ones find it.
- **An administrator who isn't in a private channel can't get into it by its settings.** Making it public, and choosing who may join
  or add people, needs the right to open it. They can still get in through a group that has the right, if they may change that group.
  That is so in Zulip too, and the history shows it.
- **Opening isn't yet reading old messages.** In a private channel with protected history, someone who may join but hasn't reads nothing,
  and someone in it reads what came after they joined. The setting (`history_public_to_subscribers`) is saved here. A1 adds the third answer, "may read this message",
  and M2 asks only that one. Private channels have protected history unless said otherwise, and public ones never do.
- A channel with protected history lets everyone create topics, and only the group for everyone counts as that. Otherwise "that topic is new" would tell
  what someone can't see. This is checked with the state after a change, when creating and when changing.

## Channels

- **The eleven settings** (who may send, join, add, remove, administer, create topics, and so on) each point to a group, with U1's code
  and Zulip's defaults. An announcement channel is one where only administrators may send. M2 applies those that are about messages.
- **Names** follow Zulip: up to 60 characters that can be printed, and `General` and `general` are the same. An archived channel keeps its name.
- **Who may create:** members, public and private. Members may also add others to every channel that they can open. Until W4 has these settings
  they have Zulip's defaults. Only moderators and above change who may delete messages.
- **A change is made completely or not at all.** Zulip saves a part of it before it finds a mistake in the rest.
- **Archived, never deleted**, as in Zulip. It stops being a default channel. A private one that everybody has left can't come back. People whose accounts are deactivated count as in it here.
- **Public on the web** is refused with Zulip's own answer for a server where that is off.
- **Deleting old messages after some days** (`message_retention_days`) is refused unless it says "as the organization", because nothing
  deletes messages yet. An owner would think that it was done.
- `rendered_description` is the description as plain text in HTML until M3 has the formatting.
- `first_message_id`, `stream_weekly_traffic` are null, and `is_recently_active` is true, until M2 has messages.
- `announce` and the messages to people who were added or removed are named in `ignored_parameters_unsupported` when a program asks for
  them, and the answer says that none were sent. M2 brings them.

## Subscriptions

- A row for each person and channel. Leaving keeps it, so the color and settings are there when they come back.
- **The number of subscribers is counted** when it is asked, only active accounts. Zulip keeps a number that can drift.
- Colors are given from Zulip's list, the first that the person doesn't use yet.
- Someone who is deactivated stays in their channels, and is in them again when they come back, as in Zulip. Until then they aren't listed.
- Removing others needs the right to administer the channel, or the channel's setting for it **and** knowing of the channel. Guests never remove others. A person always may leave.
- `POST /users/me/subscriptions` also creates channels that don't exist. That stays, because programs use it. It is saved as a whole. With
  `authorization_errors_fatal=false` channels that the person can't open are left out and listed in `unauthorized`. Not being allowed to add others always refuses everything.
- **A channel is only treated as new if this very request made it.** If someone else made one with that name first, it is an existing channel, with every check
  for that. `POST /channels/create` refuses a name that is taken. The lock decides who is first.
- **Another person's channels** (`GET /users/{id}/channels`, and whether they are in one): whoever asks has to be allowed to see the person, and gets only
  channels that they know of themselves. The second needs a channel that isn't archived.
- **Lists choose from what the rule allows.** `GET /streams` gives public channels and one's own unless a program asks for all it knows of or can open. So an
  administrator finds a private channel by its number and with `include_all`, and not in the usual list, as in Zulip.
- Changing one's own settings needs no lock. Every other change goes through U1's `Change`, which takes the lock and then looks at the right again.

## Default channels: `general`

A new server has one, **`general`**, public and default, with everyone in it. Zulip makes three, of which two are about Zulip.

- Everyone who gets an account gets the default channels: by command, by an administrator, or through a provider. Accounts are made in two places today
  (`CreateUser`, and the sign-in through a provider whose domain is trusted), so both call one new function that says which channels the account starts with.
- **An invitation decides for itself.** Its account gets the default channels only if it says so, and its own channels. So a guest can be invited to one channel and nothing else.
- Only public channels can be default ones, and only administrators choose them.
- An existing database gets `general` too, with everyone in it, also those whose accounts are turned off now. It can be renamed or archived like any other.

## Invitations

- `stream_ids` now works. Whoever invites must be able to read each channel and to add people to it. Default channels need no such right.
- **Checked when the invitation is made and again, under the lock, when it is accepted**, for one address and for a link for several people. If
  the inviter lost the right, the invitation doesn't work, as U1 does for groups. A channel that was archived meanwhile is left out.
- Copying a link, and seeing the link for several people, needs the right to give all its channels, as for groups.
- `include_realm_default_subscriptions` works. As in Zulip, a program that leaves it out gets an invitation without default channels.
  Our own page sends it, and open invitations from before get the default channels.

## Groups

A group that a channel's setting names can't be deactivated, and the answer names the channel by its number, as in Zulip. It leaves out a
channel that the person doesn't know of, which Zulip doesn't.

## Folders

Zulip's: administrators make, rename, sort and archive them, and everyone sees all of them. One with channels in it can't be archived. A folder's name can
say something about a private channel in it, so the guide for administrators will say that.

## No pages yet

W3 brings the list of channels and joining one, W4 their settings. Until then channels are made with programs that use Zulip's
API. Building pages here would mean building them twice.

## History of administration

Each change is recorded by a trigger, as for groups: a channel made, changed, archived or brought back, its settings, folders,
default channels, and who added or removed whom. Not recorded: a person's own colors and notification settings.

## Zulip's own mistakes in this area

Each gets a test:

| Notice | What went wrong | Here |
|---|---|---|
| GHSA-87p9-wprh-7rm6, GHSA-mrvp-96q6-jpvc | Invitations into channels that the inviter can't add people to | One check for both kinds, when made and when accepted |
| GHSA-rqg7-xfqg-v7q5 | Who may make which kind of channel | Creating and changing ask the same function |
| GHSA-c9wc-65fh-9x8p | Someone who left still saw facts about a channel | The one rule. There is no list of "left" channels |
| GHSA-5r8f-gq2h-fcgp | Guests read channels that they aren't in | The one rule |
| GHSA-fphq-r53h-f8qj | A bot's former owner used it in the new owner's private channels | A bot has only its own channels until B1. `include_owner_subscribed` is named as unsupported |
| GHSA-x8cx-3hq5-4wj9 | Events told the names of private channels | M4 has to ask the same rule for whom an event goes to |

## Testing

- **The rule:** a table of every kind of person against every kind of channel, for each operation that reads or changes one. For each of them
  the channel by its number is compared with the list that asks for all channels.
- **Against a real Zulip:** cases from `test_subs.py`, `test_channel_*.py` and `test_channel_folders.py`: create, subscribe, lists for each role, each setting as
  someone allowed and not, archive and bring back, folders, default channels, invitations with channels.
- **Our own:** two at once who create the same name, one of them private; removing by someone who doesn't know of the channel; a sign-in through a trusted domain; an inviter who loses the right; a database from before M1; a change
  with one mistake that changes nothing.

## Build order

Two pull requests, so that they can be read. The last closes the issue.

1. **Channels and people in them:** tables, the rule, `general`, create, lists, join, add, leave, remove. 10 operations.
2. **Settings:** change, archive, folders, default channels, own settings, invitations, groups in use. 10 operations.

## Decisions for the maintainer

1. One default channel, `general`.
2. Deleting old messages is refused until something does it, instead of saved.
3. No pages for channels until W3 and W4.

## Sources

Zulip at the pinned commit: `zerver/models/{streams,channel_folders}.py`, `zerver/lib/{streams,subscription_info,stream_color,channel_folders,string_validation}.py`,
`zerver/views/{streams,channel_folders,invite}.py`, `zerver/actions/{streams,default_streams,channel_folders,create_user}.py`, and the tests named above. Whisperwell's own code. Nothing else.

# A1: Roles and access

Design for [A1](../../paths/a1-roles-access.md), issue [#12](https://github.com/occupysaas/whisperwell/issues/12).
The maintainer asked for work to go on with the recommended choices on 2026-12-30. The last section lists the ones to look at.

Codex reviewed the first draft against Zulip's code and ours. Its fourteen findings are answered here.

## Intent

Two questions decide everything that someone gets to see or do, and each needs one answer that every later item asks:

1. **May this person do that in the organization?** Today the answers are fixed in the code: members create channels, administrators make
   links for several people. An owner has to be able to choose, also for a role of their own such as "Team leads".
2. **May this person read this message?** Messages, live events, search, files, exports and email all ask it. M2 needs the answer before it stores the first message.

## Custom roles are groups

Zulip has five fixed roles, and everything else is a group that a setting names. We keep that: **a custom role is a group with permissions.**
A second system of roles beside groups would mean two places to look for why someone may do something, and Zulip's API has no words for it.
The five roles stay as they are.

## Part 1: What people may do

### Which permissions

Nine, all that the server asks for today. Names, defaults and limits are Zulip's:

| Permission | Default | Who changes it |
|---|---|---|
| `can_create_public_channel_group` | members | administrators |
| `can_create_private_channel_group` | members | administrators |
| `can_add_subscribers_group`: add others to channels that one can open | members | administrators |
| `can_set_topics_policy_group` | members | administrators |
| `can_set_delete_message_policy_group` | moderators | administrators |
| `can_create_groups` | members | owners |
| `can_manage_all_groups` | owners | owners |
| `can_invite_users_group` | members | owners |
| `create_multiuse_invite_group` | administrators | owners |

- Each later item adds its own to the same table: deleting and moving in M6, bots in B1, emoji in M8, direct messages in M2. **A permission is only shown once something asks for it.**
- A value is a group, or people and groups, as for channels. It uses the same code: refused if the old value is another by now, and no unused groups are left behind.
- A guest never has one of these permissions, even if a list names them. The one for topics can be given to everyone, as in Zulip, and then guests have it.
- **Administrators always have the two about policies**, whatever the setting says, as in Zulip. The other seven go only by the setting, so an owner can
  take one even from themselves, and give it back.
- Only `can_manage_all_groups` can't be nobody.
- A group that a permission names can't be deactivated, also if the permission is a list with that group in it.
- **They come on top of a channel's own settings.** Someone who may not add people in general still can where they administer the channel or its setting names them.

### Where it is stored and asked

- One table with one row, one column for each permission. The functions in the database that have a fixed group today (`can_add_to_channel`, `manages_group`,
  `invitation_works`) read it, and Go asks through one function with the name of the permission.
- The page is a new tab **Permissions** in the administration, with the control that groups already have for their settings. Its
  operations are our own (`/whisperwell/1/permissions`): Zulip's is not in its documented API. Only administrators read and change them there. M4 puts
  them into the first answer of an event queue, where every program expects them.
- Every change is in the history.

### What changes with it

- **Links for several people:** whoever has the permission makes them, not only administrators. A link stops working if its maker loses the permission. It still never makes
  owners or administrators.
- **An invitation doesn't work while its maker may not invite.** Today only the role is looked at. It works again if they get the permission back, as with groups and
  channels today. Whoever wants to end one for good revokes it, which never needs the permission.
- **Whoever sees, copies or sends again an invitation needs the permission themselves**, for its kind. Otherwise an administrator could use the open link of someone who still has it.
- **Naming a group hands the permission to whoever manages that group.** They can add people, and themselves. That is so in Zulip too, and is what a team lead
  is for. The page says it when a group is chosen. Anyone who doesn't want that chooses a group of the server, such as
  "Administrators", or people by name.

## Part 2: Who reads a message

### The rule

| Message in | Who reads it |
|---|---|
| A public channel | Everyone but guests. Guests only if they are in the channel |
| A private channel with shared history | Whoever may open the channel (M1's rule), all of it |
| A private channel with protected history | Whoever may open the channel, and of its messages only those that arrived while they were in it |
| A direct conversation | The people in it, and nobody else. Administrators too have no way in |

So **a new member reads everything in a public channel, and in a private one only what comes after them unless its history is shared.** That answers the question
in the brief, and it is Zulip's rule.

- Archived channels stay readable and can't be changed.
- Whoever leaves a private channel reads nothing in it any more, unless one of its settings still lets them join or add people. Then they read what they could read before.
  If they come back it's the same: not what was written while they were away.
- Someone whose account is turned off reads nothing, and what arrives in a protected channel meanwhile stays closed to them later.
- Not allowed and not there give the same answer, "Invalid message(s)".

### How it knows what arrived while someone was there

| | How | Trade-off |
|---|---|---|
| 1. A row for each person and message, as in Zulip | "They have a row, so they received it" | A channel with 5,000 people writes 5,000 rows for one message. Zulip has a whole mechanism to put these off for people who are rarely there, which has to work out later who was in the channel when |
| **2. Remember from when to when someone was in a channel** (chosen) | One row for each time that someone joins: after which message, and until which | The rule costs nothing when a message is sent. Unread counts still need their own answer, which M5 gives |

- Each message has the number of its **arrival** in its channel. That is its own number, until it moves to another channel: then it takes **a new number from the same
  counter**. So arrivals never run backwards, whatever is moved or deleted. The people who are in the new channel at that moment read it, and those who come later don't.
- Someone was there for a message if `after < arrival` and `arrival <= until`, or there is no `until` yet. Each person has at most one open time in a channel, and the database checks that.
- **The database keeps these times itself**, by triggers on who is in a channel and on turning accounts off and on. No code can forget it.
- They are kept for every channel, public and archived ones too. A public channel that becomes a private one with protected history then has the right answer at once.
- **Everyone who is in a channel when A1 is installed** gets a time without a beginning. Nobody has written anything yet.
- **Order:** whoever joins, leaves, or has their account turned off or on locks the channels for themselves, in the order of their numbers. Only then they read the
  counter itself, in a statement of its own. The counter isn't part of a transaction, so it can't be an old value. Sending and moving lock the channel for sharing, *before* they take
  a number. Moving locks both channels in the order of their numbers, then the messages, and looks at them again. So a message can't fall on the wrong side of a boundary,
  and two changes can't block each other. **The database does this itself too**: a trigger locks and numbers every message that is stored or moved, whatever the code says.

### One place

- `readable(person)` in the database gives the ranges that someone reads: each channel or conversation, with from and until. Lists, searches and
  a single message all join it. Nothing else decides, and the table with the times is only read there.
- `audience(message)` is for events and notifications: **the people who are in the conversation and may read the message.** That is fewer than all who may read it: someone who only could
  open a public channel gets no events from it. A test checks for every kind of person and channel that the audience is exactly those who are in it and read it.
- **A move has two audiences**, the one before and the one after. Those who are only in the first are told that the message is gone, without where it went. M6 takes both in the
  transaction that moves it. An event or email that waits asks again before it goes out.
- **What is worked out from messages counts as reading them:** the first message, topics, unread counts, results and their number, edits, reactions and previews. Each comes
  only from messages that the person may read. The exception is how busy a channel is (`stream_weekly_traffic`, `is_recently_active`), which everyone sees who knows of the channel, as in Zulip.
- **What someone may do with a message** asks the first question and then a permission, never the permission alone. The function for it takes
  the person and the message, and M6 and M8 can't get at a message in another way.
- **Topics have no access of their own.** Whoever asks for the topics of a channel gets those with a message that they may read.
- **Files** (M8): whoever uploaded one, and whoever reads a message that has it. It's asked each time, so nothing goes stale.
- **Exports and email** ask as the person that they are for.
- The package `internal/access` has all of it, and gets U1's and M1's questions too: is someone in a group, which channels do they know of, may they add
  or remove people.

### Fast enough for lists

The newest messages from all of someone's channels are the hard case. Going through all messages from the newest is slow for someone whose channels are quiet, and collecting everything
and sorting it is slow for everyone. So in two steps: the newest message of each range, by an index on channel and number, and then the newest 100 of only those channels that
can have one among the first 100. Messages that moved have an index of their own, because their arrival isn't their number. An arrival is never smaller than the number, so
the end of a range also limits the numbers.

The trial before building it, on 2026-12-30 with 5,000 people, 2,000 channels, 5 million messages of which 20,000 had moved, and 450,000 times: the newest 100 took 15 to 20 ms, and gave the
same as the plain rule. The first question after a start took 200 to 350 ms, because PostgreSQL reads from disk then. Someone with only quiet channels waited 10 ms, instead of 240 ms with
the plain rule. Checking 1,000 given messages took 63 ms, who is told of a message 3 ms, and storing a message 0.04 ms.
A list of 1,000 was only measured with a cold cache, where it took a second. M2 builds its lists this way.

### What A1 stores

The tables for messages and direct conversations, with only what the rule asks for: number, channel or conversation, arrival, sender, time. M2 adds topic and
text, and decides whether years of history need splitting. Without tables the rule couldn't be tested. No operation reads or writes messages yet.

## Zulip's own mistakes in this area

| Notice | What went wrong | Here |
|---|---|---|
| GHSA-5r8f-gq2h-fcgp | Guests read new messages of channels that they aren't in | `readable` and `readers` are compared for guests too |
| GHSA-478x-rfqr-w4jf | Messages stayed readable after a move to a private channel | Access follows the channel that a message is in now. There are no rows to clean up. A test moves one |
| GHSA-c9wc-65fh-9x8p, GHSA-q3wg-jm9p-35fj | Someone who left still saw, edited and deleted | Nothing is kept from having been there. Doing something asks reading first |
| GHSA-m5j3-jp59-6f3q | Edits of old messages were sent to new subscribers | `readers` looks at the times of each person |
| GHSA-7w3h-65w5-m522 | Later edits shown after a move | M4 asks `readers` after the change, not before |
| GHSA-6c7c-7xjc-qm48, GHSA-v36w-q3m9-2xm2, GHSA-fm99-v63h-q6wv | Files readable without their message | M8 asks this rule, and has no way around it |
| GHSA-m9rx-7c4r-chrc | Exports with messages of channels that someone had left | Exports ask as the person |
| GHSA-vwqp-7j32-xfg5 | Guests saw people whom they shouldn't | Still W4, with the setting for it |

## Where we differ from Zulip

All of these are about private channels with protected history, except for the first. "Arrived while they were there" is the whole rule here. Zulip's rows come about in more ways:

- Someone whose account was turned off reads later what was written meanwhile in a direct conversation of several people. In Zulip they don't.
- A message that moves into a protected channel while someone's account is turned off stays closed to them. In Zulip they read it later, but not one that was *sent* there meanwhile.
- A message moved into a channel with shared history, which is protected later: whoever was there when it came keeps it. In Zulip only those who were in the first channel do.
- A reaction or star on an old message, or having got it as a new account while history was still shared, gives nothing after the history is protected. In Zulip it does.

## Testing

- **Permissions:** each of the nine, for someone who has it by role, by a group inside a group, by name, and not at all, on the operation that asks for it. Taken from
  administrators. Together with a channel's own settings. Lost while an invitation is open, and an administrator who tries to get someone else's link. An administrator who tries the owners' ones.
- **Messages:** a table of every kind of person against every kind of channel and conversation, with messages from before they joined, while they were there, while they were
  away and after they came back. Then the same after: made private, history shared and protected, archived, moved in, out and back, the newest one moved out, account turned off and on.
- **A database from M1** with people in channels.
- **Later read paths:** each item adds its own to one table of tests with someone who isn't allowed. M2: lists, topics, first message. M4: events. M5: counts. M6: edits and moves. M7: results and their number. M8: files, previews, reactions. N1 and D1: email and exports.
- **Order:** one transaction that waits while another joins, leaves or sends, in each order, and then many at once. Everyone reads exactly what arrived while they were there.
- **Speed**, by hand and not as a required test: 5,000 people, 2,000 channels and 5 million messages. The newest 100 that someone may read in under 50 ms, for someone with busy channels, with only quiet ones, and with many times in protected ones.
- **Against a real Zulip:** later. The permissions are compared in M4, which makes them part of the documented API. The rule for messages is compared in M2, when both can send.

## Build order

1. **Permissions:** table, functions, `internal/access` with today's questions, the page and its texts in 31 languages.
2. **Messages:** tables, times, `readable`, `readers`, tests. It closes the issue.

## Decisions for the maintainer

1. Custom roles are groups with permissions, and there is no second system. Whoever manages such a group decides who has the permission.
2. New members read a private channel only from when they joined, unless its history is shared. Public channels are open from the start.
3. Administrators can't read direct conversations or private channels that they aren't in. An export for legal reasons is D1's question.

## Sources

Zulip at the pinned commit: `zerver/models/{realms,groups}.py`, `zerver/lib/{message,streams,narrow,user_groups,soft_deactivation}.py`,
`zerver/actions/{message_edit,create_user}.py`, `zerver/views/realm.py`. Whisperwell's own code. Nothing else.

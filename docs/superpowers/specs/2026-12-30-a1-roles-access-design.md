# A1: Roles and access

Design for [A1](../../paths/a1-roles-access.md), issue [#12](https://github.com/occupysaas/whisperwell/issues/12).
The maintainer asked for work to go on with the recommended choices on 2026-12-30. The last section lists the ones to look at.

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
- Only `can_manage_all_groups` can't be nobody. Owners keep it whatever it says, as in Zulip, so nobody can lock everyone out.
- A group that a permission names can't be deactivated.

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
- **An invitation stops working if its maker may not invite any more.** Today only the role is looked at.
- An administrator can't give themselves one of the owners' permissions by way of a group: changing a *group* that such a permission names needs the
  right to manage that group, and is in the history. That is so in Zulip too. The page says it.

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
- Whoever leaves a private channel reads nothing in it any more. If they come back they read again what they could read before, but not what was written while they were away.
- Someone whose account is turned off reads nothing, and what arrives in a protected channel meanwhile stays closed to them later.
- Not allowed and not there give the same answer, "Invalid message(s)".

### How it knows what arrived while someone was there

| | How | Trade-off |
|---|---|---|
| 1. A row for each person and message, as in Zulip | "They have a row, so they received it" | A channel with 5,000 people writes 5,000 rows for one message. Zulip has a whole mechanism to put these off for people who are rarely there, which has to work out later who was in the channel when |
| **2. Remember from when to when someone was in a channel** (chosen) | One row for each time that someone joins: after which message, and until which | The rule costs nothing when a message is sent. Unread counts still need their own answer, which M5 gives |

- Each message has the number of its **arrival** in its channel. That is its own number, until it moves to another channel: then it gets the newest number there is.
  So the people who are in the new channel at that moment read it, and those who come later don't. That is what Zulip does by adding and deleting rows.
- **The database keeps these times itself**, by triggers on who is in a channel and on turning accounts off and on. No code can forget it.
- They are kept for every channel, public ones too. A public channel that becomes a private one with protected history then has the right answer at once.
- **Order:** joining and leaving lock the channel and then take the newest number. Sending and moving lock it too, for sharing, *before* they take a number.
  So a message can't fall on the wrong side of a boundary. M2 has one function that stores messages, and it does this.

### One place

- `readable(person)` in the database gives the ranges that someone reads: each channel or conversation, with from and until. Lists, searches and
  a single message all join it. Nothing else decides, and the table with the times is only read there.
- `readers(message)` is the opposite, for events and notifications: who is *in* the conversation and may read it. A test compares the two for every kind
  of person and channel.
- **What someone may do with a message** asks the first question and then a permission, never the permission alone. The function for it takes
  the person and the message, and M6 and M8 can't get at a message in another way.
- **Topics have no access of their own.** Whoever asks for the topics of a channel gets those with a message that they may read.
- **Files** (M8): whoever uploaded one, and whoever reads a message that has it. It's asked each time, so nothing goes stale.
- **Exports and email** ask as the person that they are for.
- The package `internal/access` has all of it, and gets U1's and M1's questions too: is someone in a group, which channels do they know of, may they add
  or remove people.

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

- Someone who comes back after their account was turned off reads what was written meanwhile in a direct conversation of several people. In Zulip they don't.
- Someone who starred an old message of a channel, or was mentioned in one that they weren't in, gets no access by that. In Zulip a row can come about that way.

## Testing

- **Permissions:** each of the nine, for someone who has it by role, by a group inside a group, by name, and not at all, on the operation that asks for it. Lost while an
  invitation is open. An administrator who tries the owners' ones.
- **Messages:** a table of every kind of person against every kind of channel and conversation, with messages from before they joined, while they were there, while they were
  away and after they came back. Then the same after: made private, history shared and protected, archived, moved in and out, account turned off and on.
- **Order:** people who join and leave while others send, many times at once. Everyone reads exactly what arrived while they were there.
- **Speed**, by hand and not as a required test: 5,000 people, 2,000 channels and 5 million messages. The newest 100 that someone may read in under 50 ms.
- **Against a real Zulip:** the permissions that change what the documented API answers. The rule for messages is compared in M2, when both can send.

## Build order

1. **Permissions:** table, functions, `internal/access` with today's questions, the page and its texts in 31 languages.
2. **Messages:** tables, times, `readable`, `readers`, tests. It closes the issue.

## Decisions for the maintainer

1. Custom roles are groups with permissions, and there is no second system.
2. New members read a private channel only from when they joined, unless its history is shared. Public channels are open from the start.
3. Administrators can't read direct conversations or private channels that they aren't in. An export for legal reasons is D1's question.

## Sources

Zulip at the pinned commit: `zerver/models/{realms,groups}.py`, `zerver/lib/{message,streams,narrow,user_groups,soft_deactivation}.py`,
`zerver/actions/{message_edit,create_user}.py`, `zerver/views/realm.py`. Whisperwell's own code. Nothing else.

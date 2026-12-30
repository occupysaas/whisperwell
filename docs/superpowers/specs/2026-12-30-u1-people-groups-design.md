# U1: People, roles and groups

Design for [U1](../../paths/u1-people-groups.md), issue [#8](https://github.com/occupysaas/whisperwell/issues/8). Waiting for the maintainer's approval.

Codex reviewed the first draft against Zulip's code and ours. Its twelve findings are answered here.

## Intent

Whisperwell has accounts, one kind of administrator and flat groups, all from
Gidora. Zulip has five roles, groups inside groups, and settings that name a
group ("who may add people to this one"). Channels (M1), access (A1) and
messages (M2) all ask who is in which group, so this has to be right first.

U1 builds the 25 operations that the contract gives it, moves the
administration pages to them, and removes the operations of our own that they
replace.

## The decision: one organization per server, for good

A server never holds several. A company that needs two runs two.

- With several, every query about people, messages, files and search has to name
  the organization. One that forgets it shows a company's messages to another.
- Zulip has it because zulip.com hosts many companies on one server. Hosting is
  outside this roadmap.
- An import (I1) brings one organization of a Zulip server to one of ours.
- If it is ever needed, one process can serve several databases, one for each
  organization. That needs no change to the tables.

The tables get no column for an organization.

## Approaches

| | How | Trade-off |
|---|---|---|
| **1. Zulip's model in our tables** (chosen) | One table of groups. A setting points to a group. Membership is worked out by a recursive query when it is asked | The same answers as Zulip, and one way to ask "may this person do that" for M1 and A1. A query for each question |
| 2. The same, with a table of everyone in each group, kept up to date | Fast to read | Each change to a group changes many rows, and a mistake there gives someone access silently. Zulip doesn't need it with tens of thousands of people |
| 3. Keep Gidora's groups and translate at the API | Little to change | Groups inside groups, and settings that name people, have no place there |

## Roles

`users.role` has Zulip's numbers: owner 100, administrator 200, moderator 300,
member 400, guest 600. The column `administrator` stays, but the database works
it out from the role, so code that reads it keeps working and can't disagree.

- **At least one active owner who can sign in always remains.** This is checked after a
  change of a role, an account, a link to a provider or the sign-in settings. It is
  today's rule for administrators, and stricter than Zulip's, which only counts owners.
- **Becoming an owner ends every open password link** of that account, whoever made it.
  An administrator could have kept one. Sessions and keys stay.
- **Only an owner can touch an owner.** That includes a new password link and
  removing a link to a provider, which Zulip has no operation for: otherwise an
  administrator could take over an owner's account.
- **A provider's groups make administrators, not owners.** Being in the group
  gives a member, moderator or guest the role of administrator. Leaving it makes an
  administrator a member. Owners stay owners.
- `whisperwell add-user -admin` makes an owner. In an existing database the
  administrator with the oldest account who is active and has a password or a link to a provider becomes the owner,
  and their open password links end. The others stay administrators. If there is nobody, the server
  says at the start that `add-user -admin` makes an owner.
- Custom roles are A1's.

## Groups

- **Zulip's eight system groups** replace the built-in groups `Everyone` and
  `Administrators`. Who is in them follows from the role, so nothing has to be
  kept in step. "Full members" are all members until W4 adds the waiting time.
- **Groups inside groups.** A change that would make a circle is refused.
- **One way to change anything.** Today `Administer` takes a lock, looks again whether the
  caller is an administrator, and then changes. Members will change groups too, so it becomes
  a function that takes the lock and then asks the check of that change, with the person, the group and
  the settings as they are now. Providers and accepted invitations use the same lock. So two changes can't
  make a circle together, and nobody acts on a right that they have just lost.
- **The six settings of a group** (who may manage it, add, remove, join, leave
  and mention) each point to a group. If the value is a list of people and groups, it is
  a group without a name, as in Zulip. M1 and A1 use the same for channels.
- **Deactivated, never deleted**, as in Zulip, because old messages mention them.
  A group that is inside another, or that a setting names, can't be deactivated.
- **A group that a provider manages** keeps its rule: nobody adds or removes
  people here, and it can't be joined, left or given groups inside it. Zulip has
  no such groups, so this is a listed difference. **Only someone who may manage the group can
  connect it to a provider**, change that or end it. Otherwise an administrator could get into any
  group that way. System groups, groups without a name, deactivated ones and ones with groups inside can't be connected.
- **Names** follow Zulip: up to 100 characters, not starting with `@`, `role:`,
  `user:`, `stream:` or `channel:`. `Dev` and `dev` are two groups.
- **Existing groups** keep their number, people and providers. A name that is too long is cut, a
  forbidden beginning is removed, and a number is added if the name is then taken. Administrators may
  manage them, as today, because nobody knows who made them.

Who may do what in a group, as in Zulip. Whoever manages all groups or this one may do everything in the table.
System groups never change.

| Change | Needs | Default |
|---|---|---|
| Name, description, settings, deactivate, bring back, **take out** a group inside | manage | Whoever made it |
| Add people, **put in** a group | add members | Whoever made it |
| Take people out | remove members | Nobody else |
| Join | join, or add members | Nobody else |
| Leave | leave, or remove members | Everyone |
| Mention (M2) | mention | Everyone |

A guest never has the right to manage, add, remove or join, even if a list names them. A setting can't be the group
for everyone on the internet, and only "leave" and "mention" can be everyone. If a change says what the old value was and it
is another by now, it is refused. M1 and A1 use this same code for channels.

**One function answers "is this person in this group"**, for active accounts only, and another "may this person do what this
setting guards". Nothing else reads the tables of groups for that. A1 moves them
into its package.

Until W4 lets an owner choose, the organization's settings have Zulip's defaults: members
create groups and invite by email, administrators make invitation links, owners manage
all groups, and everyone, guests included, sees everyone.

## People

- **Everyone sees everyone's email address**, guests included, which is Zulip's default. Today only
  administrators do. U3 adds the personal setting that hides it. The column for
  it comes now.
- **`avatar_url` is always an address on our server**, one picture for everyone
  until U3. Zulip leaves it empty for a program to work out an address at
  gravatar.com, which would tell another company who uses the server.
- **Bots** get their columns (kind and owner), and `GET /users` shows them. Creating
  and changing one is B1's. Deactivating a person deactivates their bots.
- **Changing an email address, and creating an account with a password,** need a
  permission that only someone at the server can give in Zulip. Ours is
  `whisperwell allow create-users ADDRESS`, and `change-emails`; `disallow` takes it back. It belongs to the account
  and not to the address, and **works only while the person is an administrator**. Deactivating ends it. Without it the
  answer is Zulip's. Nobody but an owner changes an owner's address. Changing an address signs the person out and removes their
  password links, and the old address gets an email.
- **Deactivating** keeps what it does now (sessions, keys and password links go) and
  also revokes the invitations that the person made. The optional email to them works. Deleting their
  messages or profile at the same time is refused with an error until M6, and never ignored:
  the administrator would think that it was done.
- **Bringing someone back** gives them their role and groups, but no keys. They sign in again.

## Invitations

Today an administrator creates the account at once and hands over a password
link. In Zulip an invitation comes first and the account when it is accepted.
U1 changes to that.

- An invitation has an address, a role, groups, who made it, and when it ends
  (10 days unless said otherwise, or never). Its secret is stored as a hash, so nobody can read it later.
- **Send again and copy the link both make a new secret, and the old link stops
  working.** The page says so. Zulip can't copy a link, so that is an operation of our own, for administrators. It is what a server
  without email uses.
- **A link for several people** is also in the list that Zulip's web app shows,
  so its secret is stored as it is. It gives a new account and nothing of an existing one. Whoever opens it types
  their address and has to confirm it by email, because an address that nobody checked could later
  match a colleague's sign-in through a provider. So a server without email has no such links.
- **Who may invite as what:** owners invite owners. Administrators invite
  administrators and moderators. Others invite members and guests. **Someone who
  isn't an owner doesn't see, copy or send again an invitation for owners.** Zulip shows administrators
  the link, and they could use it for themselves.
- **An invitation never changes an existing account.** An address that has one is skipped, as in Zulip.
- When someone accepts, the server checks again, under the lock, that whoever invited them is active and may
  still give that role and those groups. If not, the invitation doesn't work. Using it up and making the account are one step.
- **Limits:** 100 addresses at once, and in 24 hours 100 emails for each member and 1,000 for each
  administrator, sending again included. Zulip only has limits on servers where strangers create organizations.
- `stream_ids` other than `[]` is refused as unknown channels until M1. The welcome text is named in
  `ignored_parameters_unsupported` until M2.

### Accepting

| | Passwords are on | Passwords are off |
|---|---|---|
| Invitation to an address | `/join` asks for a name and a password. A provider works too | `/join` sends them to sign in through the provider |
| Link for several people | `/join`, after confirming the address | Can't be made, and one from before says why it doesn't work. U2 adds it |

**A provider can use up an invitation** if it says that the address is verified, and it is the main provider or the
one that is trusted with the address's domain. That is stricter than for an existing account today. If a domain is listed for
another provider, it doesn't work, as today. An invitation for an owner or administrator also needs the invitation's link: the person opens `/join`
first and signs in from there.

## The pages

In Administration, with the rules in `docs/agents.md`:

- **People:** a menu for the role in place of "promote" and "demote", and a filter for
  active and deactivated.
- **Groups:** description, groups inside a group, who may do what, and
  deactivated groups. The group opens in the large dialog, and create and edit in a small one.
- **Invitations**, a new tab: open invitations, invite, send again, copy, revoke.

The list of people keeps our own operation, because Zulip's has no pages and no search. Members who aren't
administrators manage their groups through the API until W4 has a place for it.

New text is written by Claude, checked by Codex and by `check:locales`, in all 31 languages.

## Comparing with Zulip

New cases for `test/parity`, each from a named test in `test_users.py`,
`test_user_groups.py` or `test_invite.py`:

| Area | Cases |
|---|---|
| People | List, one by number and by address, `me`; as owner, member and guest; a deactivated and an unknown person |
| Roles | Each step up and down as owner, administrator and member; the last owner |
| Deactivate | Someone, oneself, the last owner, an owner as administrator; bring back |
| Groups | Create, change, settings as a group and as a list with `old` values; every setting as someone allowed and not; name rules; deactivate one in use |
| Groups inside groups | Add, remove, a circle, membership direct and not |
| Invitations | Each role as each role; an address twice, a wrong one, one with an account; list, send again, revoke, as the inviter, another member and an administrator |

A test for each read and each change also has someone who isn't allowed. Our own tests cover what Zulip
doesn't have: each finding about access above, two changes at once, and a database from before U1 that is upgraded.

## History of administration

D1 shows it, and what isn't recorded now is lost. Each migration also extends the triggers that record changes: the role by its
number, groups inside groups, the settings, the description, connecting a provider, the two permissions, and an invitation made, sent
again, used or revoked. Never a secret. An invitation is recorded with its number, not the address, as emails are left out today.

## Not in U1

- **Live events.** M4 builds the queues. Each change to people and groups is one
  function, so M4 has one place to add its event.
- Messages of the kind "you were added to a group" (M2), the personal settings and real pictures (U3), the
  organization's settings (W4), custom roles (A1).

## Build order

Each is a pull request of its own, so that it can be read. The last closes the issue.

1. **Roles and people:** migration, roles, the owner rules, 10 operations, the People page.
2. **Groups:** migration, membership, settings, 9 operations, the Groups page.
3. **Invitations:** migration, 6 operations, `/join`, the Invitations page.

## Decisions for the maintainer

1. One organization per server, for good.
2. Everyone, guests included, sees email addresses until U3, as in Zulip.
3. An existing database gets one owner, and provider groups never make owners.
4. Only someone who may manage a group can connect it to a provider.
5. An invited person has no account until they accept.
6. Three pull requests instead of one.

## Sources

Zulip at the pinned commit: `zerver/models/{users,groups,realms,prereg_users}.py`, `zerver/lib/{users,user_groups}.py`,
`zerver/views/{users,user_groups,invite}.py`, `zerver/actions/{users,user_groups,invites,create_user}.py`, and the tests named above. Whisperwell's own code from Gidora. Nothing else.

# U1: People, roles and groups

Design for [U1](../../paths/u1-people-groups.md), issue [#8](https://github.com/occupysaas/whisperwell/issues/8). Approved by the maintainer on 2026-12-30.

Codex reviewed the first draft against Zulip's code and ours. Its twelve findings, and the twelve of a second review, are answered here.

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
it out from the role, so code that reads it keeps working and can't disagree. PostgreSQL refuses to write such a column, so
the first pull request changes everything that writes it: `AddUser`, `changeAccount`, `createPerson`, `setAdministrator` and the trigger for the history.

- **At least one active owner who can sign in always remains.** This is checked after a
  change of a role, an account, a link to a provider or the sign-in settings. It is
  today's rule for administrators, and stricter than Zulip's, which only counts owners.
- **Becoming an owner ends the account's password, password links, sessions and keys.** An administrator could have
  used a password link and got into the account before. The person comes back through their provider, or with a new link that only an
  owner can make. Before confirming, the owner sees which providers the account is linked to. Zulip keeps all of these, so this is a listed
  difference. The first owner of an existing database keeps their password.
- **What an owner's confirmation can't show:** a link to a provider stays, and the page names the provider but not whose
  identity it is. Someone who had got into the account before could have linked their own. An owner in doubt removes the links
  first. The page says which there are when it was opened.
- **An administrator from before roles** who got that from a provider's group looks like one who was made by hand: the old
  database didn't keep the difference. Emptying the list of groups leaves them administrators, as it did until now. Their next
  sign-in while the list has groups settles it.
- **Only an owner can touch an owner's role, account or ways in.** (Administrators can change their name, as in Zulip.) That includes a new password link and
  removing a link to a provider, which Zulip has no operation for: otherwise an
  administrator could take over an owner's account.
- **A provider's groups make administrators, not owners.** The account keeps the role it had before, and gets it back when
  the person leaves the group or an owner or administrator empties the list of such groups. An administrator who was made by hand and
  is in none of the groups becomes a member at the next sign-in, as today. Owners stay owners. A role that someone sets by hand
  replaces the one that was kept.
- `whisperwell add-user -admin` makes an owner. In an existing database one administrator becomes the owner, and the others
  stay administrators: the oldest active account that can sign in, by the same test as today (a password while passwords are
  on, or a link to a provider that is set up). Only the running server knows the providers, so it does this at its first
  start and not in the migration. That account's open password links, sessions and keys end. If there is nobody, the server's log says to run
  `allow-passwords` and `add-user -admin`.
- Custom roles are A1's.

## Groups

- **Zulip's eight system groups** replace the built-in groups `Everyone` and
  `Administrators`. Who is directly in them follows from the role, so nothing has to be
  kept in step, and each is inside the next, as in Zulip: owners, administrators, moderators, full members, members,
  everyone, everyone on the internet. So an owner is also in all the others, but in "nobody" there is nobody.
  "Full members" are all members until W4 adds the waiting time.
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
  - **Connecting empties the group**, after a warning. People come back when they next sign in through the provider. Otherwise
    someone whom the provider doesn't know would stay in it forever.
  - Ending the connection leaves everyone in it, and the group is managed here again.
  - Choosing another provider to decide about groups changes all of them at once. It needs the right to manage every
    connected group, and empties them too.
- **Names** follow Zulip: up to 100 characters, not starting with `@`, `role:`,
  `user:`, `stream:` or `channel:`. `Dev` and `dev` are two groups.
- **Existing groups** keep their number, people and providers. Forbidden beginnings are removed until none is left, the name is cut to
  90 characters, an empty one becomes `group`, and if the name is taken, ` 2`, ` 3` and so on follow. The index that
  ignores capitals makes way for one that doesn't. Administrators may
  manage them, as today, because nobody knows who made them.

Who may do what in a group, as in Zulip. Whoever manages all groups or this one may do everything in the table except mention.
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

- **Only administrators see email addresses**, as today, and people their own. The approved design said that everyone, guests
  included, sees them because that is Zulip's default. **That was wrong:** the comparison with a real Zulip showed it, and
  `zerver/actions/create_realm.py` has the rule. Everyone sees them only in organizations of the type "business", and in most others only
  administrators do. So the build keeps the careful one until the maintainer decides. U3 adds the personal setting. The column for
  it comes now, and the operations already follow it. Others see `user5@` and the site's name instead, as in Zulip.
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
  Links to providers stay, because they belong to the person and not to the address. An account is never handed to somebody else that
  way: deactivate it and invite the new person.
- **Deactivating** keeps what it does now (sessions, keys and password links go) and
  also revokes the invitations that the person made. The optional email to them works. Deleting their
  messages or profile at the same time is refused with an error until M6, and never ignored:
  the administrator would think that it was done.
- **Bringing someone back** gives them their role and groups, but no keys. They sign in again.

## Invitations

Today an administrator creates the account at once and hands over a password
link. In Zulip an invitation comes first and the account when it is accepted.
U1 changes to that.

- **An invitation to an address** has a role, groups, who made it, and when it ends
  (10 days unless said otherwise, or never). Its secret is stored as a hash, so nobody can read it later.
- **For an invitation to an address, "send again" and "copy the link" both make a new secret, and the old link stops
  working.** The page says so. Zulip can't copy a link, so that is an operation of our own, for administrators **who could give that role and
  every one of those groups themselves**: with the link they could accept the invitation in someone's place. It is what a server
  without email uses.
- **A link for several people** is also in the list that Zulip's web app shows,
  so its secret is stored as it is. It gives a new account and nothing of an existing one. Whoever opens it types
  their address and has to confirm it by email, because an address that nobody checked could later
  match a colleague's sign-in through a provider. So a server without email has no such links. Copying it changes nothing. To
  replace it, revoke it and make another.
- **A link for several people never makes owners or administrators**, because anyone who gets hold of it can use it. Zulip allows it, so this is a listed difference.
- **Who may invite as what:** guests and bots can't use invitations at all. Owners invite owners. Administrators invite
  administrators and moderators. Moderators and members invite members and guests. **Someone who
  isn't an owner doesn't see, copy or send again an invitation for owners.** Zulip shows administrators
  the link, and they could use it for themselves.
- **An invitation never changes an existing account.** An address that has one is skipped, as in Zulip.
- When someone accepts, the server checks again, under the lock, that whoever invited them is active and may
  still give that role and those groups. If not, the invitation doesn't work. Using it up and making the account are one step.
- **Limits:** 100 addresses at once, and in 24 hours 100 emails for each member and 1,000 for each
  administrator, sending again included, and one to the same address in 5 minutes. They are counted under the lock, before
  anything is sent, so two requests at once can't pass together. A request that is over the limit sends nothing. Zulip only has limits on servers where strangers create organizations.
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
first and signs in from there. If they sign in without it, **no account is made while that invitation is open**, and the page says
to use the link. Otherwise an ordinary account would take the address, and the invitation could never be used.

## The pages

In Administration, with the rules in `docs/agents.md`:

- **People:** a menu for the role in place of "promote" and "demote", and a filter for
  active and deactivated.
- **Groups:** description, groups inside a group, who may do what, and
  deactivated groups. The group opens in the large dialog, and create and edit in a small one.
- **Invitations**, a new tab: open invitations, invite, send again, copy, revoke.

The list of people keeps our own operation, because Zulip's has no pages and no search. Members who aren't
administrators manage their groups through the API until W4 has a place for it.

The Groups page leaves out who may mention a group until M2 brings messages. The API has the setting now.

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
doesn't have: each rule about access above, each role in each system group, two changes at once (a circle, the limit for invitations, the last two
owners), and a database from before U1 that is upgraded.

### Zulip's own mistakes in this area

Zulip fixed these before our pin. Each gets a test here, so that the port doesn't bring it back:

| Notice | What went wrong | Here |
|---|---|---|
| GHSA-xgvh-hg6v-gwjm | With passwords off, a link for several people still made an account | The server refuses it, and not only the page |
| GHSA-wj76-pcqr-mf9f | An invitation worked after its end | The end is part of the query that uses it up |
| GHSA-mrvp-96q6-jpvc | An invitation put people where the inviter couldn't | Checked when it is made and when it is accepted. M1 does the same for channels |
| GHSA-6v98-m5x5-phqj | Someone deactivated kept access, through a cache | We have no cache of sessions: each request asks whether the account is active |
| GHSA-c3cp-ggg5-9xw5 | A member made their own bot an administrator | Owning a bot never allows changing its role |
| GHSA-vwqp-7j32-xfg5 | Guests saw people whom they shouldn't | Guests see everyone until W4 has the setting. Every way to a person already goes through one function |
| GHSA-6xmj-2wcm-p2jc | An invitation worked in another organization | There is only one |

## History of administration

D1 shows it, and what isn't recorded now is lost. Each migration also extends the triggers that record changes: the role by its
number, groups inside groups, the settings, the description, a group deactivated or brought back, a provider connected, changed or taken away, the two permissions, and an invitation made, sent
again, copied (for one address that replaces its secret, for several people it doesn't), used or revoked. Never a secret. An invitation is recorded with its number, not the address, as emails are left out today.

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
2. ~~Everyone, guests included, sees email addresses until U3, as in Zulip.~~ Open again: Zulip shows them to administrators
   only, except in organizations of the type "business". Built that way until the maintainer decides.
3. An existing database gets one owner, and provider groups never make owners.
4. Only someone who may manage a group can connect it to a provider.
5. An invited person has no account until they accept.
6. Three pull requests instead of one.

## Sources

Zulip at the pinned commit: `zerver/models/{users,groups,realms,prereg_users}.py`, `zerver/lib/{users,user_groups}.py`,
`zerver/views/{users,user_groups,invite}.py`, `zerver/actions/{users,user_groups,invites,create_user}.py`, and the tests named above. Whisperwell's own code from Gidora. Nothing else.

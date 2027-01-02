# Security review for 0.1.0

**Not all of 0.1.0 was read.** On 2027-01-02 more features came into the release, after this review: scheduled messages,
reminders and drafts on the server, link previews, bots that answer from another server, messages from Gidora and
Jira, the import from Slack, and the interface for programs made for Slack. Another AI looked for mistakes in each, but none of
them had a security review like this one.

Item [L2](../paths/l2-security-review.md). On 2026-12-31, Grok read the whole code of that day in four parts,
and Claude checked each finding in the code and fixed what was real. Grok then read the fixes,
and found that two of them left a gap. Claude closed those. Codex read that last change only for
whether it does what it should, not for security, and Grok hasn't read it. On 2027-01-01 Claude read all
the fixes again and found no gap. Codex declined to look for any, but compared the tests with what the fixes
promise, and five tests were added. All three are AI. No person has
reviewed it yet, and nobody attacked a running server.

To report a problem, see [SECURITY.md](../../SECURITY.md).

## What was read

| Part | What it covers |
|---|---|
| Access | Messages, topics, search, reactions, polls, presence, events, channels, groups, permissions, guests, bots, moves, histories, addresses, the administrators' log, exports |
| Accounts | Passwords, sessions, keys, sign-in services, invitations, forgotten passwords, roles, limits on guessing, requests from other sites |
| Content and files | Uploads, previews, temporary links, Markdown, formulas, linkifiers, the web app, imports, storage in a bucket |
| Outside | Addresses that work without a sign-in, webhooks, email, outgoing requests, proxies, limits, logs, the container and the GitHub workflows |

## Found and fixed

| Severity | What was wrong | Now |
|---|---|---|
| High | If a proxy was in front that `WHISPERWELL_PROXIES` didn't name, a stranger could have so many passwords checked at once that the memory ran out | At most four are checked at the same time. Others wait up to five seconds |
| Medium | Leaving or joining a channel by its name told guests and members that a private channel exists | The answer is the same as for a name that nobody has. Whoever may make or rename channels can still find out that a name is taken |
| Low | After a move, people could see in their own topic settings that a topic had older messages which they can't read | Their settings change as if there were none |
| Low | A sign-in service on the internet could send our server, with its secret, to a program on the same computer | Our server sends nothing to such an address, unless the sign-in service is on that computer itself |

## Known, and left as it is

- **A new owner of a bot gets its old key with it.** The former owner may still know that key. The
  new owner is told so, and can make a new one.
- **The text of a link can name another site than its address.** That's so in all Markdown.
- **An import has no limit on the size of files.** Whoever runs the server chooses what to import.
- **Someone can keep the sign-in busy.** Whoever sends very many passwords at once can make others
  wait or try again. Nobody's account is locked, and who is signed in notices nothing.
- **Programs have no general limit on requests.** Only wrong passwords, keys and some expensive
  requests are limited.

## Not looked at

- Known weaknesses in packages: a workflow on GitHub looks for them.
- A running server under attack, real sign-in services, and real mail servers.

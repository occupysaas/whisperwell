# Security policy

Report a security problem in private. Don't open a public issue for one.

## How to report

Email **security@occupysaas.com**.

Say which version or commit you used, how to reproduce the problem, and what an
attacker gains. Don't include:

- passwords, tokens or keys that work
- real people's messages or data
- the address or account details of a live server

If a credential has leaked, revoke it first. Please wait until a fix is
published before describing the problem in public. We'll say when that is.

Whisperwell is a port of Zulip, so a problem here may exist there too. Say so if
you think it does. Report that one to Zulip as well, in private, as
[its security policy](https://github.com/zulip/zulip/security/policy) describes.

We look each day for security notices of Zulip, and [write down](docs/upstream.md#answering) whether each is
about us. One person maintains this, and nobody stands in for them yet.

## Supported versions

There is no release yet. Until 0.1.0, fixes go to `main` only. After that:

| Version | Security fixes |
| --- | --- |
| The latest release | Yes, while it is the latest |
| From 1.0.0 on, the release before that | For 90 days after the newer release |
| Pre-releases, and anything else | No |

A published version is never replaced. The fix is a new release.

## How soon

One person maintains Whisperwell, so these are targets, not a contract.

- We confirm that a report arrived within 7 days.
- If someone who is not signed in can read or change other people's data, or take over an account: a fix, or a way to block it, within 30 days.
- Any other security problem: a fix in the next release, and within 90 days.

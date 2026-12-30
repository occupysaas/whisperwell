# U2: Sign-in for browsers, apps and bots

Issue: [#9](https://github.com/occupysaas/whisperwell/issues/9)

- **Area:** People
- **Size:** Large
- **Needs:** [U1](u1-people-groups.md)
- **For 0.1.0:** yes
- **Unblocks:** [P1](p1-phone-app-check.md), [B1](b1-bots-webhooks.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- ZeroAuthy and other OpenID Connect providers, passwords, and API keys the way that Zulip's apps expect them.
- Remove access everywhere at once when someone is deactivated.

## Out of scope

- SAML.

## Code areas

- `internal/auth`

## Decisions needed

- How long a phone stays signed in.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-u2-sign-in-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-u2-sign-in.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `u2-sign-in`. The pull request says `Closes #9`.

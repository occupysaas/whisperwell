# M1: Channels and subscriptions

Issue: [#11](https://github.com/occupysaas/whisperwell/issues/11)

- **Area:** Messages
- **Size:** Large
- **Needs:** [U1](u1-people-groups.md)
- **For 0.1.0:** yes
- **Unblocks:** [A1](a1-roles-access.md), [W3](w3-sidebar-inbox.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Public, private and announcement channels, subscriptions, folders and personal channel settings.

## Out of scope

- Guests from other companies.

## Code areas

- `internal/channels`

## Decisions needed

- The default channels.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m1-channels-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m1-channels.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m1-channels`. The pull request says `Closes #11`.

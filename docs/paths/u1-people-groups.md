# U1: People, roles and groups

Issue: [#8](https://github.com/occupysaas/whisperwell/issues/8)

- **Area:** People
- **Size:** Large
- **Needs:** [F5](f5-parity-tests.md)
- **For 0.1.0:** yes
- **Unblocks:** [U2](u2-sign-in.md), [U3](u3-profiles-presence.md), [M1](m1-channels.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Users, bots, roles and user groups, groups inside groups included.
- Invite, deactivate and bring back.

## Out of scope

- Several organizations on one server.

## Code areas

- `internal/people`
- `web/src/admin`

## Decisions needed

- Whether one server can ever hold several organizations.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-u1-people-groups-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-u1-people-groups.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `u1-people-groups`. The pull request says `Closes #8`.

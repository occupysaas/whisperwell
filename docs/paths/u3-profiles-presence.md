# U3: Profiles, status and settings

Issue: [#10](https://github.com/occupysaas/whisperwell/issues/10)

- **Area:** People
- **Size:** Medium
- **Needs:** [U1](u1-people-groups.md)
- **For 0.1.0:** yes
- **Unblocks:** [W4](w4-search-settings.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Profiles, custom fields, status, who is online, and personal settings, on the same API.

## Out of scope

- Themes made by users.

## Code areas

- `internal/people`
- `web/src/settings`

## Decisions needed

- Whether presence can be switched off for everyone.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-u3-profiles-presence-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-u3-profiles-presence.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `u3-profiles-presence`. The pull request says `Closes #10`.

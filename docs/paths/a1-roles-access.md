# A1: Roles and access

Issue: [#12](https://github.com/occupysaas/whisperwell/issues/12)

- **Area:** Messages
- **Size:** Large
- **Needs:** [M1](m1-channels.md)
- **For 0.1.0:** yes
- **Unblocks:** [M2](m2-messages-topics.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Roles for administrators and members, and custom ones.
- One place that decides access to channels, topics, messages and files. The API, live updates, search, exports and email all use it.
- Tests with someone who isn't allowed, for every read path.

## Out of scope

- Approval steps.

## Code areas

- `internal/access`
- `web/src/admin`

## Decisions needed

- What a new member may read from before they joined.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-a1-roles-access-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-a1-roles-access.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `a1-roles-access`. The pull request says `Closes #12`.

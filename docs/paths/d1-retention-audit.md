# D1: Keeping, exporting and auditing

Issue: [#43](https://github.com/occupysaas/whisperwell/issues/43)

- **Area:** Administration
- **Size:** Large
- **Needs:** [M6](m6-edit-move-delete.md)
- **For 0.1.0:** yes
- **Unblocks:** [L2](l2-security-review.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Rules for deleting old messages by channel, export of everything, and a log of administrator actions.

## Out of scope

- Legal holds.

## Code areas

- `internal/retention`
- `internal/audit`

## Decisions needed

- Whether administrators can export private messages, and who is told.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-d1-retention-audit-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-d1-retention-audit.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `d1-retention-audit`. The pull request says `Closes #43`.

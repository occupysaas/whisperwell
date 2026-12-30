# I1: Import from Zulip

Issue: [#40](https://github.com/occupysaas/whisperwell/issues/40)

- **Area:** Moving in
- **Size:** Large
- **Needs:** [M6](m6-edit-move-delete.md), [M8](m8-reactions-files.md)
- **For 0.1.0:** yes
- **Unblocks:** [I2](i2-import-slack.md), [I3](i3-move-ourselves.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Read Zulip's own export files: people, channels, messages, flags and files.
- Run again after a stop. Compare counts afterwards.

## Out of scope

- Live copying.

## Code areas

- `internal/imports`

## Decisions needed

- Which Zulip versions are supported.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-i1-import-zulip-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-i1-import-zulip.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `i1-import-zulip`. The pull request says `Closes #40`.

# M6: Edit, move and delete

Issue: [#17](https://github.com/occupysaas/whisperwell/issues/17)

- **Area:** Messages
- **Size:** Large
- **Needs:** [M4](m4-event-queues.md), [M3](m3-formatting.md)
- **For 0.1.0:** yes
- **Unblocks:** [P1](p1-phone-app-check.md), [S2](s2-slack-methods.md), [I1](i1-import-zulip.md), [D1](d1-retention-audit.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Edit with history, move messages between topics and channels, resolve topics, and delete.
- Access follows the message when it moves.

## Out of scope

- Undo for everything.

## Code areas

- `internal/messages`

## Decisions needed

- Who may move other people's messages.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m6-edit-move-delete-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m6-edit-move-delete.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m6-edit-move-delete`. The pull request says `Closes #17`.

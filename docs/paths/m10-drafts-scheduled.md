# M10: Drafts, scheduled messages and reminders

Issue: [#21](https://github.com/occupysaas/whisperwell/issues/21)

- **Area:** Messages
- **Size:** Medium
- **Needs:** [M4](m4-event-queues.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Drafts on every device, messages sent later, and reminders.

## Out of scope

- Repeating messages.

## Code areas

- `internal/messages`

## Decisions needed

- What happens when access is lost before sending.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m10-drafts-scheduled-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m10-drafts-scheduled.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m10-drafts-scheduled`. The pull request says `Closes #21`.

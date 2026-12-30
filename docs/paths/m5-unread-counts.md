# M5: Unread counts and flags

Issue: [#16](https://github.com/occupysaas/whisperwell/issues/16)

- **Area:** Messages
- **Size:** Large
- **Needs:** [M4](m4-event-queues.md)
- **For 0.1.0:** yes
- **Unblocks:** [W1](w1-message-view.md), [N1](n1-email-notifications.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Read, starred and mentioned flags, muted topics and followed topics.
- Counts that stay right across devices.

## Out of scope

- Reminders.

## Code areas

- `internal/flags`

## Decisions needed

- How counts are kept fast for someone with a million unread messages.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m5-unread-counts-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m5-unread-counts.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m5-unread-counts`. The pull request says `Closes #16`.

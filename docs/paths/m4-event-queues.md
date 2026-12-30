# M4: Live events

Issue: [#15](https://github.com/occupysaas/whisperwell/issues/15)

- **Area:** Messages
- **Size:** Large
- **Needs:** [M2](m2-messages-topics.md)
- **For 0.1.0:** yes
- **Unblocks:** [M5](m5-unread-counts.md), [M6](m6-edit-move-delete.md), [M8](m8-reactions-files.md), [M10](m10-drafts-scheduled.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Register a queue, wait for events and recover after a break, exactly as Zulip's apps expect.
- Never send an event about something the person can't see.
- A load test with thousands of people online.

## Out of scope

- Push notifications.

## Code areas

- `internal/events`

## Decisions needed

- How queues survive a restart and more than one server.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m4-event-queues-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m4-event-queues.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m4-event-queues`. The pull request says `Closes #15`.

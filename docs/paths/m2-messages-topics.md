# M2: Messages and topics

Issue: [#13](https://github.com/occupysaas/whisperwell/issues/13)

- **Area:** Messages
- **Size:** Large
- **Needs:** [A1](a1-roles-access.md)
- **For 0.1.0:** yes
- **Unblocks:** [M3](m3-formatting.md), [M4](m4-event-queues.md), [M7](m7-search.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Send to a channel and topic, or directly to people, and read them back in order.
- Keep Zulip's message identifiers and order rules, because its apps depend on them.

## Out of scope

- Editing (M6).

## Code areas

- `internal/messages`

## Decisions needed

- How messages are split in storage for years of history.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m2-messages-topics-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m2-messages-topics.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m2-messages-topics`. The pull request says `Closes #13`.

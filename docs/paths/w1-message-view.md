# W1: Reading messages

Issue: [#22](https://github.com/occupysaas/whisperwell/issues/22)

- **Area:** Web app
- **Size:** Large
- **Needs:** [M5](m5-unread-counts.md)
- **For 0.1.0:** yes
- **Unblocks:** [W2](w2-compose.md), [W3](w3-sidebar-inbox.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- A Vue app that opens a channel, topic or direct message and scrolls through years of history smoothly.
- Keep the reader's place when new messages arrive.

## Out of scope

- Writing.

## Code areas

- `web/src/messages`

## Decisions needed

- What we keep from Zulip's design and what we change.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-w1-message-view-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-w1-message-view.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `w1-message-view`. The pull request says `Closes #22`.

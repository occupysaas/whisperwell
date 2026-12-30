# W3: Sidebar, inbox and recent conversations

Issue: [#24](https://github.com/occupysaas/whisperwell/issues/24)

- **Area:** Web app
- **Size:** Large
- **Needs:** [W1](w1-message-view.md), [M1](m1-channels.md)
- **For 0.1.0:** yes
- **Unblocks:** [W4](w4-search-settings.md), [W5](w5-keyboard-accessibility.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Channels, topics and direct messages with counts, an inbox of everything unread, and quick switching.

## Out of scope

- Custom layouts.

## Code areas

- `web/src/navigation`

## Decisions needed

- The first page people see.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-w3-sidebar-inbox-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-w3-sidebar-inbox.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `w3-sidebar-inbox`. The pull request says `Closes #24`.

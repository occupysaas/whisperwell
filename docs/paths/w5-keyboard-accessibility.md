# W5: Keyboard and screen readers

Issue: [#26](https://github.com/occupysaas/whisperwell/issues/26)

- **Area:** Web app
- **Size:** Medium
- **Needs:** [W2](w2-compose.md), [W3](w3-sidebar-inbox.md)
- **For 0.1.0:** yes
- **Unblocks:** [P4](p4-desktop-app.md), [I3](i3-move-ourselves.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Zulip's main shortcuts, a clear order for screen readers, and announcements for new messages that don't interrupt.

## Out of scope

- Custom shortcuts.

## Code areas

- `web/src`

## Decisions needed

- How often new messages are announced.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-w5-keyboard-accessibility-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-w5-keyboard-accessibility.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `w5-keyboard-accessibility`. The pull request says `Closes #26`.

# W2: Writing messages

Issue: [#23](https://github.com/occupysaas/whisperwell/issues/23)

- **Area:** Web app
- **Size:** Large
- **Needs:** [W1](w1-message-view.md), [M8](m8-reactions-files.md)
- **For 0.1.0:** yes
- **Unblocks:** [W5](w5-keyboard-accessibility.md), [B4](b4-calls.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Write with preview, mentions, emoji, files, and drafts kept in the browser.

## Out of scope

- A visual editor.

## Code areas

- `web/src/compose`

## Decisions needed

- Whether Enter sends.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-w2-compose-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-w2-compose.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `w2-compose`. The pull request says `Closes #23`.

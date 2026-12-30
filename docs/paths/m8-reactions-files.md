# M8: Reactions, emoji and files

Issue: [#19](https://github.com/occupysaas/whisperwell/issues/19)

- **Area:** Messages
- **Size:** Medium
- **Needs:** [M4](m4-event-queues.md)
- **For 0.1.0:** yes
- **Unblocks:** [W2](w2-compose.md), [P1](p1-phone-app-check.md), [S2](s2-slack-methods.md), [I1](i1-import-zulip.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Emoji reactions, custom emoji, uploads and thumbnails.
- A file opens only for people who can see a message that holds it.

## Out of scope

- Virus scanning.

## Code areas

- `internal/files`
- `internal/reactions`

## Decisions needed

- Limits on file size.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m8-reactions-files-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m8-reactions-files.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m8-reactions-files`. The pull request says `Closes #19`.

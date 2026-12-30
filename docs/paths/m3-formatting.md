# M3: Message formatting

Issue: [#14](https://github.com/occupysaas/whisperwell/issues/14)

- **Area:** Messages
- **Size:** Large
- **Needs:** [M2](m2-messages-topics.md)
- **For 0.1.0:** yes
- **Unblocks:** [M6](m6-edit-move-delete.md), [M7](m7-search.md), [M9](m9-link-previews.md), [B1](b1-bots-webhooks.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- The same formatted result as Zulip: mentions, links, code, math, quotes, polls and spoilers.
- Never let a message run code in a reader's browser.

## Out of scope

- Link previews (M9).

## Code areas

- `internal/markup`

## Decisions needed

- Which Go library is the base, and how differences are tested.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m3-formatting-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m3-formatting.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m3-formatting`. The pull request says `Closes #14`.

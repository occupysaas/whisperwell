# M7: Search and filters

Issue: [#18](https://github.com/occupysaas/whisperwell/issues/18)

- **Area:** Messages
- **Size:** Large
- **Needs:** [M2](m2-messages-topics.md), [M3](m3-formatting.md)
- **For 0.1.0:** yes
- **Unblocks:** [W4](w4-search-settings.md), [P1](p1-phone-app-check.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Zulip's search filters and full-text search, limited to what the reader may see.

## Out of scope

- Search inside files.

## Code areas

- `internal/search`

## Decisions needed

- Whether PostgreSQL search is enough, measured with ten million messages.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m7-search-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m7-search.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m7-search`. The pull request says `Closes #18`.

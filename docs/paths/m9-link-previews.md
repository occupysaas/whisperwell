# M9: Link previews

Issue: [#20](https://github.com/occupysaas/whisperwell/issues/20)

- **Area:** Messages
- **Size:** Medium
- **Needs:** [M3](m3-formatting.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Previews for web pages and for Gidora, Sophidora and Servidora links.
- Fetch safely, and never show a reader something they couldn't open themselves.

## Out of scope

- Previews inside email.

## Code areas

- `internal/previews`

## Decisions needed

- Whether previews of outside sites are on by default.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-m9-link-previews-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-m9-link-previews.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `m9-link-previews`. The pull request says `Closes #20`.

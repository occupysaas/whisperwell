# I3: Move OccupySaaS from Zulip, and a guide

Issue: [#42](https://github.com/occupysaas/whisperwell/issues/42)

- **Area:** Moving in
- **Size:** Medium
- **Needs:** [I1](i1-import-zulip.md), [F2](f2-run-stock-zulip.md), [W4](w4-search-settings.md), [W5](w5-keyboard-accessibility.md)
- **For 0.1.0:** later. It starts once the first release is deployed (the maintainer, 2027-01-01)
- **Notes:** maintainer-only

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Move our own Zulip to Whisperwell, use it for two weeks, and write the guide.

## Out of scope

- Moving customers.

## Code areas

- `docs/moving-from-zulip.md`

## Decisions needed

- When to go back.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-i3-move-ourselves-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-i3-move-ourselves.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `i3-move-ourselves`. The pull request says `Closes #42`.

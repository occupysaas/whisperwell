# F2: Run stock Zulip for the team

Issue: [#4](https://github.com/occupysaas/whisperwell/issues/4)

- **Area:** Foundation
- **Size:** Small
- **Needs:** nothing
- **For 0.1.0:** yes
- **Notes:** maintainer-only
- **Unblocks:** [I3](i3-move-ourselves.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Install Zulip unmodified, sign in through ZeroAuthy, and use it for OccupySaaS itself.
- Write down which features people use in the first month.

## Out of scope

- Changing Zulip.

## Code areas

- `docs/research`

## Decisions needed

- Which features 0.1.0 can leave out.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-f2-run-stock-zulip-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-f2-run-stock-zulip.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `f2-run-stock-zulip`. The pull request says `Closes #4`.

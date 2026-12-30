# D2: Watch Zulip's security fixes

Issue: [#44](https://github.com/occupysaas/whisperwell/issues/44)

- **Area:** Administration
- **Size:** Small
- **Needs:** [F5](f5-parity-tests.md)
- **For 0.1.0:** yes
- **Notes:** maintainer-only
- **Unblocks:** [L2](l2-security-review.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Check each Zulip security release, decide whether it applies to us, and record the answer.
- Run once a week and after every announcement.

## Out of scope

- Following Zulip's new features.

## Code areas

- `docs/upstream.md`

## Decisions needed

- Who does it when the maintainer is away.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-d2-upstream-watch-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-d2-upstream-watch.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `d2-upstream-watch`. The pull request says `Closes #44`.

# F5: Compare with a real Zulip server

Issue: [#7](https://github.com/occupysaas/whisperwell/issues/7)

- **Area:** Foundation
- **Size:** Large
- **Needs:** [F4](f4-api-contract.md)
- **For 0.1.0:** yes
- **Unblocks:** [U1](u1-people-groups.md), [D2](d2-upstream-watch.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Send the same requests to a stock Zulip and to Whisperwell, and compare answers and events.
- Turn Zulip's own tests into cases, one area at a time. Each later item adds its area.
- Show parity by area on one page.

## Out of scope

- Load tests.

## Code areas

- `test/parity`

## Decisions needed

- Which differences are ignored, such as identifiers and times.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-f5-parity-tests-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-f5-parity-tests.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `f5-parity-tests`. The pull request says `Closes #7`.

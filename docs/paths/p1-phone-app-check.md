# P1: Zulip's phone app against our server

Issue: [#28](https://github.com/occupysaas/whisperwell/issues/28)

- **Area:** Apps and notifications
- **Size:** Large
- **Needs:** [M6](m6-edit-move-delete.md), [M8](m8-reactions-files.md), [M7](m7-search.md), [U2](u2-sign-in.md)
- **For 0.1.0:** no
- **Unblocks:** [P2](p2-own-phone-apps.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Run a build of the Apache-2.0 `zulip-flutter` app against Whisperwell, and fix the server until reading, writing, search and settings work.

## Out of scope

- Our own brand (P2).
- Push (P3).

## Code areas

- `test/mobile`
- `docs/compat`

## Decisions needed

- Which app version we support.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-p1-phone-app-check-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-p1-phone-app-check.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `p1-phone-app-check`. The pull request says `Closes #28`.

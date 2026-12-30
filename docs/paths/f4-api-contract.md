# F4: API contract from Zulip

Issue: [#6](https://github.com/occupysaas/whisperwell/issues/6)

- **Area:** Foundation
- **Size:** Large
- **Needs:** [F3](f3-skeleton-from-gidora.md)
- **For 0.1.0:** yes
- **Unblocks:** [F5](f5-parity-tests.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Take the operations that 0.1.0 needs from `zerver/openapi/zulip.yaml`, with a script as in Gidora.
- Report the version and feature level that Zulip's phone app expects.
- Generated Go and TypeScript types, and a mock server.

## Out of scope

- Slack's API.

## Code areas

- `api/`
- `internal/api`
- `web/src/api`
- `web/mock`

## Decisions needed

- Which of the 167 operations are in 0.1.0.
- Which feature level to report, and what to do with calls we don't support.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-f4-api-contract-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-f4-api-contract.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `f4-api-contract`. The pull request says `Closes #6`.

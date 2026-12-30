# B4: Voice and video calls

Issue: [#35](https://github.com/occupysaas/whisperwell/issues/35)

- **Area:** Bots and suite
- **Size:** Medium
- **Needs:** [W2](w2-compose.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Start a call from a conversation with a self-hosted, permissively licensed video server.

## Out of scope

- Building a video server.

## Code areas

- `internal/calls`

## Decisions needed

- Which video server.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-b4-calls-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-b4-calls.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `b4-calls`. The pull request says `Closes #35`.

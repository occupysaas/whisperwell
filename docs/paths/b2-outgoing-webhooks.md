# B2: Outgoing webhooks and commands

Issue: [#33](https://github.com/occupysaas/whisperwell/issues/33)

- **Area:** Bots and suite
- **Size:** Medium
- **Needs:** [B1](b1-bots-webhooks.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Call a service when a bot is mentioned, with signatures and retries.
- Block private network addresses.

## Out of scope

- Running code on the server.

## Code areas

- `internal/webhooks`

## Decisions needed

- Which slash commands exist.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-b2-outgoing-webhooks-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-b2-outgoing-webhooks.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `b2-outgoing-webhooks`. The pull request says `Closes #33`.

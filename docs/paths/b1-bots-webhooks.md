# B1: Bots and incoming webhooks

Issue: [#32](https://github.com/occupysaas/whisperwell/issues/32)

- **Area:** Bots and suite
- **Size:** Medium
- **Needs:** [M3](m3-formatting.md), [U2](u2-sign-in.md)
- **For 0.1.0:** yes
- **Unblocks:** [B2](b2-outgoing-webhooks.md), [B3](b3-suite-messages.md), [S1](s1-slack-contract.md), [L2](l2-security-review.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Bots with their own keys and limits, and incoming webhooks, the Slack-compatible one included.

## Out of scope

- Zulip's ninety or so ready-made integrations.

## Code areas

- `internal/bots`
- `internal/webhooks`

## Decisions needed

- Which ready-made integrations to port first.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-b1-bots-webhooks-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-b1-bots-webhooks.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `b1-bots-webhooks`. The pull request says `Closes #32`.

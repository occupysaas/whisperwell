# S1: Slack API contract

Issue: [#36](https://github.com/occupysaas/whisperwell/issues/36)

- **Area:** Slack's API
- **Size:** Large
- **Needs:** [B1](b1-bots-webhooks.md)
- **For 0.1.0:** no
- **Unblocks:** [S2](s2-slack-methods.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Build a contract from Slack's MIT-licensed sources: the current `node-slack-sdk` types, and the 2021 `slack-api-specs` for the 174 older operations.
- Map Slack's threads to topics, and its identifiers to ours.

## Out of scope

- Copying Slack's documentation.

## Code areas

- `api/slack`
- NOTICE

## Decisions needed

- Which methods the most used apps call.
- How a Slack thread becomes a topic.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s1-slack-contract-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s1-slack-contract.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s1-slack-contract`. The pull request says `Closes #36`.

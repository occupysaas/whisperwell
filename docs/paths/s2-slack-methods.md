# S2: Slack's main methods

Issue: [#37](https://github.com/occupysaas/whisperwell/issues/37)

- **Area:** Slack's API
- **Size:** Large
- **Needs:** [S1](s1-slack-contract.md), [M6](m6-edit-move-delete.md), [M8](m8-reactions-files.md)
- **For 0.1.0:** no
- **Unblocks:** [S3](s3-slack-events.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Send, update and read messages, list channels and people, reactions and files, with Slack's tokens and permission names.

## Out of scope

- Administration methods.

## Code areas

- `internal/slack`

## Decisions needed

- What a missing feature answers.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s2-slack-methods-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s2-slack-methods.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s2-slack-methods`. The pull request says `Closes #37`.

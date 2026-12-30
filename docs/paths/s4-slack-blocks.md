# S4: Slack's buttons and forms

Issue: [#39](https://github.com/occupysaas/whisperwell/issues/39)

- **Area:** Slack's API
- **Size:** Large
- **Needs:** [S3](s3-slack-events.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Show messages with blocks, buttons and pop-up forms, and send the answers back.

## Out of scope

- Full visual match.

## Code areas

- `internal/slack`
- `web/src/messages`

## Decisions needed

- What the phone app shows for them.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s4-slack-blocks-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s4-slack-blocks.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s4-slack-blocks`. The pull request says `Closes #39`.

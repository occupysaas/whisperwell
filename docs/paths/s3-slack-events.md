# S3: Slack events and socket mode

Issue: [#38](https://github.com/occupysaas/whisperwell/issues/38)

- **Area:** Slack's API
- **Size:** Large
- **Needs:** [S2](s2-slack-methods.md)
- **For 0.1.0:** no
- **Unblocks:** [S4](s4-slack-blocks.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Deliver events by web request and by socket, signed as Slack's libraries expect.

## Out of scope

- Slack's app store.

## Code areas

- `internal/slack`

## Decisions needed

- Retry rules.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s3-slack-events-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s3-slack-events.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s3-slack-events`. The pull request says `Closes #38`.

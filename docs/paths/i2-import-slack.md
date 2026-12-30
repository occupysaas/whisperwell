# I2: Import from Slack

Issue: [#41](https://github.com/occupysaas/whisperwell/issues/41)

- **Area:** Moving in
- **Size:** Large
- **Needs:** [I1](i1-import-zulip.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Read Slack's export, following Zulip's Apache-2.0 importer.
- Say before starting what Slack leaves out, such as private messages on some plans.

## Out of scope

- Getting around Slack's export limits.

## Code areas

- `internal/imports`

## Decisions needed

- How threads become topics.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-i2-import-slack-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-i2-import-slack.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `i2-import-slack`. The pull request says `Closes #41`.

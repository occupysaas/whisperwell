# B3: Messages from the rest of the suite

Issue: [#34](https://github.com/occupysaas/whisperwell/issues/34)

- **Area:** Bots and suite
- **Size:** Medium
- **Needs:** [B1](b1-bots-webhooks.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Gidora, Sophidora, Servidora, SalesCompel, SereneHR and Greetwell post to channels, with one topic for each record.
- SereneHR never sends private details.

## Out of scope

- Changing records from chat.

## Code areas

- `docs/integrations`
- `internal/webhooks`

## Decisions needed

- Which events are on by default.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-b3-suite-messages-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-b3-suite-messages.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `b3-suite-messages`. The pull request says `Closes #34`.

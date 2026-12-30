# P3: Push notification service

Issue: [#30](https://github.com/occupysaas/whisperwell/issues/30)

- **Area:** Apps and notifications
- **Size:** Large
- **Needs:** [P2](p2-own-phone-apps.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Send through Apple and Google for our own apps, with message text encrypted between server and phone.
- Self-hosted servers register with it.
- Free for small teams at least, because paying for push is a common complaint.

## Out of scope

- Other people's apps.

## Code areas

- `cmd/push`
- `internal/push`

## Decisions needed

- Who pays to run it, and its limits.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-p3-push-service-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-p3-push-service.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `p3-push-service`. The pull request says `Closes #30`.

# P2: Our own phone apps

Issue: [#29](https://github.com/occupysaas/whisperwell/issues/29)

- **Area:** Apps and notifications
- **Size:** Large
- **Needs:** [P1](p1-phone-app-check.md)
- **For 0.1.0:** no
- **Notes:** maintainer-only
- **Unblocks:** [P3](p3-push-service.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Fork the app with our name, icons and notices, and publish it for iPhone and Android.

## Out of scope

- New phone features.

## Code areas

- a separate repository

## Decisions needed

- Whose developer accounts publish it.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-p2-own-phone-apps-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-p2-own-phone-apps.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `p2-own-phone-apps`. The pull request says `Closes #29`.

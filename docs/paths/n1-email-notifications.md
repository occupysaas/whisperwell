# N1: Notifications in the browser and by email

Issue: [#27](https://github.com/occupysaas/whisperwell/issues/27)

- **Area:** Apps and notifications
- **Size:** Medium
- **Needs:** [M5](m5-unread-counts.md)
- **For 0.1.0:** yes
- **Unblocks:** [L2](l2-security-review.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Browser notifications, and email about missed messages with a reply address.

## Out of scope

- Digests.

## Code areas

- `internal/notifications`

## Decisions needed

- How long to wait before sending email.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-n1-email-notifications-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-n1-email-notifications.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `n1-email-notifications`. The pull request says `Closes #27`.

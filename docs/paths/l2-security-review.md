# L2: Security review

Issue: [#46](https://github.com/occupysaas/whisperwell/issues/46)

- **Area:** Release
- **Size:** Large
- **Needs:** [I3](i3-move-ourselves.md), [N1](n1-email-notifications.md), [B1](b1-bots-webhooks.md), [D1](d1-retention-audit.md), [D2](d2-upstream-watch.md)
- **For 0.1.0:** yes
- **Notes:** maintainer-only
- **Unblocks:** [L3](l3-release-0-1-0.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Review access, files, sign-in, public endpoints and logs against the finished 0.1.0 scope.
- Fix or record every finding.

## Out of scope

- A paid audit.

## Code areas

- `docs/security`

## Decisions needed

- Who reviews it besides the maintainer.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-l2-security-review-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-l2-security-review.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `l2-security-review`. The pull request says `Closes #46`.

# L3: Release 0.1.0

Issue: [#47](https://github.com/occupysaas/whisperwell/issues/47)

- **Area:** Release
- **Size:** Medium
- **Needs:** [L1](l1-release-pipeline.md), [L2](l2-security-review.md)
- **For 0.1.0:** yes
- **Notes:** maintainer-only

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Known gaps, install guide, release notes and the announcement.
- `scripts/smoke-upgrade.sh`, which starts a published release, fills it and upgrades it. It is written right after
  `v0.1.0-rc.1`, the first release to start from. 0.1.0 isn't approved without it. L1 left it, because it needs a release.

## Out of scope

- Work on later items.

## Code areas

- `docs/`
- CHANGELOG.md

## Decisions needed

- What has to be true before it is called ready.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-l3-release-0-1-0-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-l3-release-0-1-0.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `l3-release-0-1-0`. The pull request says `Closes #47`.

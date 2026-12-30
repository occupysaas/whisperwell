# L1: Release pipeline

Issue: [#45](https://github.com/occupysaas/whisperwell/issues/45)

- **Area:** Release
- **Size:** Medium
- **Needs:** [F3](f3-skeleton-from-gidora.md)
- **For 0.1.0:** yes
- **Unblocks:** [L3](l3-release-0-1-0.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Signed images and binaries, a Docker Compose install, upgrade and backup steps, copied from Gidora and adapted.

## Out of scope

- Hosting for customers.

## Code areas

- `.github/workflows/`
- `deploy/`

## Decisions needed

- Which install methods 0.1.0 supports.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-l1-release-pipeline-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-l1-release-pipeline.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `l1-release-pipeline`. The pull request says `Closes #45`.

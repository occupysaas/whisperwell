# F3: Server and app skeleton from Gidora

Issue: [#5](https://github.com/occupysaas/whisperwell/issues/5)

- **Area:** Foundation
- **Size:** Large
- **Needs:** [F1](f1-port-rules.md)
- **For 0.1.0:** yes
- **Unblocks:** [F4](f4-api-contract.md), [L1](l1-release-pipeline.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Copy Gidora's server, store and migrations, accounts, groups, single sign-on, email, files, app shell, languages and CI at one recorded commit.
- Remove everything about issues, boards, sprints and workflows.
- Start, sign in and see an empty app in Docker Compose.

## Out of scope

- Product features.

## Code areas

- `cmd/`
- internal/server, internal/store, internal/auth, internal/mail
- `web/`
- `.github/workflows/`

## Decisions needed

- Which Gidora packages come across.
- Whether Greetwell's live updates fit, or Zulip's event queues need their own.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-f3-skeleton-from-gidora-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-f3-skeleton-from-gidora.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `f3-skeleton-from-gidora`. The pull request says `Closes #5`.

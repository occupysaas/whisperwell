# F1: Port rules and notices

Issue: [#3](https://github.com/occupysaas/whisperwell/issues/3)

- **Area:** Foundation
- **Size:** Small
- **Needs:** nothing
- **For 0.1.0:** yes
- **Notes:** maintainer-only
- **Unblocks:** [F3](f3-skeleton-from-gidora.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- PORTING.md: Zulip's Apache-2.0 code may be read, translated and adapted, unlike in our clean-room projects. Slack's may not.
- Keep Zulip's copyright and NOTICE text, say which files are adapted, and don't use the Zulip name or logo as our brand.
- AGENTS.md, CONTRIBUTING.md, SECURITY.md and the pull request template. Allow Grok beside Codex.
- The labels `path`, `claimed` and `maintainer-only`.

## Out of scope

- Any code.

## Code areas

- repository root
- `.github/`

## Decisions needed

- The pinned Zulip version that everything is ported from.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-f1-port-rules-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-f1-port-rules.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `f1-port-rules`. The pull request says `Closes #3`.

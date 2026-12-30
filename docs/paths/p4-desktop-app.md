# P4: Desktop app

Issue: [#31](https://github.com/occupysaas/whisperwell/issues/31)

- **Area:** Apps and notifications
- **Size:** Medium
- **Needs:** [W5](w5-keyboard-accessibility.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- If a desktop app is needed, write our own in Rust around the web app, with our name and update channel.

## Out of scope

- Forking `zulip-desktop`.
- A second interface beside the web app.

## Code areas

- a separate repository

## Decisions needed

- Whether an installable web page is enough.
- Which Rust framework.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-p4-desktop-app-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-p4-desktop-app.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `p4-desktop-app`. The pull request says `Closes #31`.

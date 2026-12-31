# P4: Desktop app

Issue: [#31](https://github.com/occupysaas/whisperwell/issues/31)

- **Area:** Apps and notifications
- **Size:** Medium
- **Needs:** [W5](w5-keyboard-accessibility.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- If a desktop app is needed, write our own in Rust, with a native interface, our name and our update channel. It talks to the server through the same API as the web app and other programs.
- It has to need little memory. That is why it doesn't show the web app inside.

## Out of scope

- Forking `zulip-desktop`.
- Electron, or a web page in a window of its own (a web view).
- Everything that the web app can do. Administration can stay in the browser.

## Code areas

- a separate repository

## Decisions needed

- Whether to have one at all.
- Which Rust framework. It needs a licence that we accept, right-to-left text and all our languages, and screen readers.
- How much memory it may use, measured with a large organization.
- Which parts of the web app it has at first.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-p4-desktop-app-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-p4-desktop-app.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `p4-desktop-app`. The pull request says `Closes #31`.

# W4: Search, settings and administration

Issue: [#25](https://github.com/occupysaas/whisperwell/issues/25)

- **Area:** Web app
- **Size:** Large
- **Needs:** [W3](w3-sidebar-inbox.md), [M7](m7-search.md), [U3](u3-profiles-presence.md)
- **For 0.1.0:** yes
- **Unblocks:** [I3](i3-move-ourselves.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Search with filters, personal settings, channel settings and organization settings.

## Out of scope

- Billing.

## Code areas

- `web/src/search`
- `web/src/settings`
- `web/src/admin`

## Decisions needed

- Which Zulip settings we drop.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-w4-search-settings-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-w4-search-settings.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `w4-search-settings`. The pull request says `Closes #25`.

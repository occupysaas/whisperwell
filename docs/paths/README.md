# Whisperwell roadmap

This page splits Whisperwell into items that several people and their agents can build at once. Each has a one-page brief here and an issue labelled `path`. The design behind it is [the roadmap design](../superpowers/specs/2026-12-29-whisperwell-roadmap-design.md).

**Only the "Needs" column decides the order.** An item can be claimed when everything it needs has merged. GitHub shows the same on each issue as "Blocked by".

## Free on day one

- [F1](f1-port-rules.md) Port rules and notices (maintainer-only)
- [F2](f2-run-stock-zulip.md) Run stock Zulip for the team (maintainer-only)

Merging F1 frees [F3](f3-skeleton-from-gidora.md) (Server and app skeleton from Gidora).

The live status is always the issue list:

```bash
gh issue list -R occupysaas/whisperwell --label path --state open --limit 100
```

## Items

### Foundation

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [F1 Port rules and notices](f1-port-rules.md) (maintainer-only) | Small | nothing | yes | [#3](https://github.com/occupysaas/whisperwell/issues/3) |
| [F2 Run stock Zulip for the team](f2-run-stock-zulip.md) (maintainer-only) | Small | nothing | yes | [#4](https://github.com/occupysaas/whisperwell/issues/4) |
| [F3 Server and app skeleton from Gidora](f3-skeleton-from-gidora.md) | Large | F1 | yes | [#5](https://github.com/occupysaas/whisperwell/issues/5) |
| [F4 API contract from Zulip](f4-api-contract.md) | Large | F3 | yes | [#6](https://github.com/occupysaas/whisperwell/issues/6) |
| [F5 Compare with a real Zulip server](f5-parity-tests.md) | Large | F4 | yes | [#7](https://github.com/occupysaas/whisperwell/issues/7) |

### People

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [U1 People, roles and groups](u1-people-groups.md) | Large | F5 | yes | [#8](https://github.com/occupysaas/whisperwell/issues/8) |
| [U2 Sign-in for browsers, apps and bots](u2-sign-in.md) | Large | U1 | yes | [#9](https://github.com/occupysaas/whisperwell/issues/9) |
| [U3 Profiles, status and settings](u3-profiles-presence.md) | Medium | U1 | yes | [#10](https://github.com/occupysaas/whisperwell/issues/10) |

### Messages

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [M1 Channels and subscriptions](m1-channels.md) | Large | U1 | yes | [#11](https://github.com/occupysaas/whisperwell/issues/11) |
| [A1 Roles and access](a1-roles-access.md) | Large | M1 | yes | [#12](https://github.com/occupysaas/whisperwell/issues/12) |
| [M2 Messages and topics](m2-messages-topics.md) | Large | A1 | yes | [#13](https://github.com/occupysaas/whisperwell/issues/13) |
| [M3 Message formatting](m3-formatting.md) | Large | M2 | yes | [#14](https://github.com/occupysaas/whisperwell/issues/14) |
| [M4 Live events](m4-event-queues.md) | Large | M2 | yes | [#15](https://github.com/occupysaas/whisperwell/issues/15) |
| [M5 Unread counts and flags](m5-unread-counts.md) | Large | M4 | yes | [#16](https://github.com/occupysaas/whisperwell/issues/16) |
| [M6 Edit, move and delete](m6-edit-move-delete.md) | Large | M4, M3 | yes | [#17](https://github.com/occupysaas/whisperwell/issues/17) |
| [M7 Search and filters](m7-search.md) | Large | M2, M3 | yes | [#18](https://github.com/occupysaas/whisperwell/issues/18) |
| [M8 Reactions, emoji and files](m8-reactions-files.md) | Medium | M4 | yes | [#19](https://github.com/occupysaas/whisperwell/issues/19) |
| [M9 Link previews](m9-link-previews.md) | Medium | M3 | later | [#20](https://github.com/occupysaas/whisperwell/issues/20) |
| [M10 Drafts, scheduled messages and reminders](m10-drafts-scheduled.md) | Medium | M4 | later | [#21](https://github.com/occupysaas/whisperwell/issues/21) |

### Web app

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [W1 Reading messages](w1-message-view.md) | Large | M5 | yes | [#22](https://github.com/occupysaas/whisperwell/issues/22) |
| [W2 Writing messages](w2-compose.md) | Large | W1, M8 | yes | [#23](https://github.com/occupysaas/whisperwell/issues/23) |
| [W3 Sidebar, inbox and recent conversations](w3-sidebar-inbox.md) | Large | W1, M1 | yes | [#24](https://github.com/occupysaas/whisperwell/issues/24) |
| [W4 Search, settings and administration](w4-search-settings.md) | Large | W3, M7, U3 | yes | [#25](https://github.com/occupysaas/whisperwell/issues/25) |
| [W5 Keyboard and screen readers](w5-keyboard-accessibility.md) | Medium | W2, W3 | yes | [#26](https://github.com/occupysaas/whisperwell/issues/26) |

### Apps and notifications

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [N1 Notifications in the browser and by email](n1-email-notifications.md) | Medium | M5 | yes | [#27](https://github.com/occupysaas/whisperwell/issues/27) |
| [P1 Zulip's phone app against our server](p1-phone-app-check.md) | Large | M6, M8, M7, U2 | later | [#28](https://github.com/occupysaas/whisperwell/issues/28) |
| [P2 Our own phone apps](p2-own-phone-apps.md) (maintainer-only) | Large | P1 | later | [#29](https://github.com/occupysaas/whisperwell/issues/29) |
| [P3 Push notification service](p3-push-service.md) | Large | P2 | later | [#30](https://github.com/occupysaas/whisperwell/issues/30) |
| [P4 Desktop app](p4-desktop-app.md) | Medium | W5 | later | [#31](https://github.com/occupysaas/whisperwell/issues/31) |

### Bots and suite

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [B1 Bots and incoming webhooks](b1-bots-webhooks.md) | Medium | M3, U2 | yes | [#32](https://github.com/occupysaas/whisperwell/issues/32) |
| [B2 Outgoing webhooks and commands](b2-outgoing-webhooks.md) | Medium | B1 | later | [#33](https://github.com/occupysaas/whisperwell/issues/33) |
| [B3 Messages from the rest of the suite](b3-suite-messages.md) | Medium | B1 | later | [#34](https://github.com/occupysaas/whisperwell/issues/34) |
| [B4 Voice and video calls](b4-calls.md) | Medium | W2 | later | [#35](https://github.com/occupysaas/whisperwell/issues/35) |

### Slack's API

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [S1 Slack API contract](s1-slack-contract.md) | Large | B1 | later | [#36](https://github.com/occupysaas/whisperwell/issues/36) |
| [S2 Slack's main methods](s2-slack-methods.md) | Large | S1, M6, M8 | later | [#37](https://github.com/occupysaas/whisperwell/issues/37) |
| [S3 Slack events and socket mode](s3-slack-events.md) | Large | S2 | later | [#38](https://github.com/occupysaas/whisperwell/issues/38) |
| [S4 Slack's buttons and forms](s4-slack-blocks.md) | Large | S3 | later | [#39](https://github.com/occupysaas/whisperwell/issues/39) |

### Moving in

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [I1 Import from Zulip](i1-import-zulip.md) | Large | M6, M8 | yes | [#40](https://github.com/occupysaas/whisperwell/issues/40) |
| [I2 Import from Slack](i2-import-slack.md) | Large | I1 | later | [#41](https://github.com/occupysaas/whisperwell/issues/41) |
| [I3 Move OccupySaaS from Zulip, and a guide](i3-move-ourselves.md) (maintainer-only) | Medium | I1, F2, W4, W5 | yes | [#42](https://github.com/occupysaas/whisperwell/issues/42) |

### Administration

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [D1 Keeping, exporting and auditing](d1-retention-audit.md) | Large | M6 | yes | [#43](https://github.com/occupysaas/whisperwell/issues/43) |
| [D2 Watch Zulip's security fixes](d2-upstream-watch.md) (maintainer-only) | Small | F5 | yes | [#44](https://github.com/occupysaas/whisperwell/issues/44) |

### Release

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [L1 Release pipeline](l1-release-pipeline.md) | Medium | F3 | yes | [#45](https://github.com/occupysaas/whisperwell/issues/45) |
| [L2 Security review](l2-security-review.md) (maintainer-only) | Large | I3, N1, B1, D1, D2 | yes | [#46](https://github.com/occupysaas/whisperwell/issues/46) |
| [L3 Release 0.1.0](l3-release-0-1-0.md) (maintainer-only) | Medium | L1, L2 | yes | [#47](https://github.com/occupysaas/whisperwell/issues/47) |

## Claiming

- **Claim:** comment `claiming` on the issue. The maintainer confirms by adding `claimed` and assigning you.
- **First comment wins** until the maintainer confirms or declines it.
- **Release:** comment `released` if you stop, and say where the work stands.
- **Finish:** the pull request says `Closes #<issue>`.

## Zulip's old mistakes

Whoever designs an item that ports a part of Zulip reads [the security notices about that part](../upstream-before.md)
and the [later ones](../upstream.md#answers). The design names them, and says what keeps us from each mistake.

## Free items

An item is free when its issue is open, it has no `claimed` label and no waiting `claiming` comment, everything it needs has merged, and it isn't `maintainer-only` (unless you are the maintainer).

## Shared files

Two free items can still touch the same file. The ones to watch are the API contract, the database migrations, the language files and the route list.

- Change them in the smallest commit you can, and merge from `main` before opening the pull request.
- A migration takes its number when its branch merges: the next one after the latest on `main`. Never edit one that has merged.

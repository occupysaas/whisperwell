# Whisperwell: roadmap design

Status: draft for maintainer approval (2026-12-29).

## Intent

Whisperwell is an open-source, self-hosted team chat in Go and Vue. It is a port of Zulip: it speaks Zulip's API, keeps its topics, and works with programs written for it. Later it works with Zulip's Apache-2.0 phone app and answers Slack's API too.

Zulip is good and free, so a port has to give a reason to exist: one sign-in, design and install with the rest of the suite, compatibility with Slack's API, and push notifications that don't need Zulip's paid plan. Until 0.1.0, the suite uses stock Zulip.

## Decisions

- **This is a port, not clean-room work.** Zulip is Apache-2.0, so its code may be read, translated and adapted. Its notices stay, and changed files say so.
- **Zulip's API comes first.** Matching it gives a real server to compare with, keeps bots written for Zulip working, and lets its phone app work later.
- **A stock Zulip server is the judge.** F5 sends the same requests to both and compares the answers. Every later item adds its own area.
- **One access rule.** Messages, events, search, files and email all ask the same code (A1).
- **Pin one Zulip version.** We don't follow its new features. We do check every security release (D2).
- **Phones after 0.1.0.** The check with Zulip's phone app (P1) isn't needed for the release.
- **A desktop app, if we need one, is our own, in Rust** (P4), not a fork of Zulip's.
- **Slack after 0.1.0**, from Slack's MIT-licensed libraries.

## Release 0.1.0

31 of the 45 items make up 0.1.0. The [roadmap](../../paths/README.md) marks them.

## Not planned for 0.1.0

- Slack's API
- Phone apps, Zulip's included, a desktop app, and push notifications
- Import from Slack
- Voice and video calls
- Several organizations on one server
- Zulip's ready-made integrations beyond incoming webhooks

## The longest chain

This order decides how soon 0.1.0 can ship, whatever the number of people:

F1 → F3 → F4 → F5 → U1 → M1 → A1 → M2 → M4 → M5 → W1 → W3 → W4 → I3 → L2 → L3

Give these items to the most available person first. Everything else can run beside them.

## Every plan keeps the same shape

1. Review Zulip's public changelog since the last plan, where the item is about compatibility.
2. Observe or read the permitted sources in `PORTING.md`, and record what you learned in your own words in `docs/compat/observations/`.
3. Storage, through a forward-only migration with an upgrade test.
4. API operations, with the source of each.
5. Behavior, with access checks on every read path.
6. Interface, translated and usable by keyboard.
7. Tests, including one with someone who isn't allowed.
8. Documentation, decisions and known gaps.

## Risks

- **Copied code drifts from its sibling.** A security fix in one project must reach the others. F3 records the source commit, and security fixes name the sibling repositories to check.
- **After the port, Zulip's fixes no longer merge.** D2 is a weekly duty for as long as the product exists.
- **Small differences break the apps.** The phone app relies on details of events, identifiers and unread counts. F5 has to exist before features.
- **A port can take a long time to be as good as the original.** Stock Zulip stays in use until I3 shows that Whisperwell can replace it for our own team.
- **Agents agree with each other.** The reviewer of a task is never the model that wrote it.

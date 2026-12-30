# F3: Server and app skeleton from Gidora

Status: approved by the maintainer (2026-12-29).

## Intent

Start Whisperwell from code that already works in the suite, so that sign-in,
email, files, languages, the look and CI are the same as in Gidora. When this is
done, someone can run `docker compose up`, sign in and see an empty app.

It has no chat features. It has no Zulip API either: that is F4.

## Source

`occupysaas/gidora` at `761cc5bc9863c8d383eccb28ec3ac216fa83b85d`
(2026-12-29). `docs/siblings.md` records it, with a table of each package that
came across, so that a security fix in one project can be carried to the other.

## Approaches

1. **Copy chosen packages into an empty module (picked).** Every file that
   arrives has a reason to be here. The parts that touch projects have to be cut
   out by hand.
2. **Copy everything, then delete the issue tracker.** It builds from the first
   minute, but `internal/server` imports 40 packages and there are over 100
   migrations about issues. Leftovers would stay for years.
3. **Move the common parts to a shared Go module.** Fixes would reach every
   product at once. It is the best end state, but it changes several released
   products first and would hold up all of this roadmap. Worth its own item.

## What comes across

| From Gidora | Into Whisperwell | Changes |
|---|---|---|
| `internal/httpapi`, `mail`, `audit`, `pictures`, `outbound`, `s3` | same names | Names and texts only |
| `internal/store` | same | New first migration, no index on issue summaries |
| `internal/auth`: sessions, passwords, forgotten passwords, sign-in limits, OpenID Connect, groups from the provider, invitations | same | Integer user ids. No project scopes |
| `internal/users`: people and groups | `internal/people`, the name U1 uses | No projects or notifications |
| `internal/attachments`: only storing bytes in PostgreSQL or S3 | `internal/files`, the name M8 uses | Nothing about issues. No endpoints yet |
| `internal/server`, `cmd/gidora` | `internal/server`, `cmd/whisperwell` | Written again around what is left: serve, `add-user`, health check |
| `web/src`: `ui`, `app`, `stores`, `account`, `people`, sign-in pages, i18n, styles, font | same | Only what the server still offers |
| `web/src/locales` | same | Every language, with only the texts still used |
| `api/overlay.json`: session, tokens, people, groups, password, OpenID Connect, sign-in settings, email settings | `api/` | Moved from `/rest/gidora/1/` to `/whisperwell/1/` |
| CI, release-independent scripts, `Dockerfile`, `compose.yaml`, sign-off check | same | `WHISPERWELL_` settings, jobs for what exists |

## What stays behind

- Everything about projects, issues, boards, sprints, workflows, fields, search,
  dashboards, automation, reports and Jira import.
- `internal/access`: its rules are about projects. A1 writes ours. Until then the
  only rule is "administrator or not".
- `internal/events`, `notifications`, `push` and `webhooks`: M4, N1, P3 and B1
  need different ones.
- `internal/avatars`: U3.
- The rich text editor: Zulip's messages are Markdown, so W2 starts differently.
- OAuth apps: Zulip's programs use API keys (U2).
- SCIM. Signing in through ZeroAuthy works without it, but someone removed in
  ZeroAuthy has to be deactivated here too. U2 decides whether 0.1.0 needs it.

## Decisions

- **Live updates: Zulip's event queues, in M4.** Greetwell's don't exist yet, and
  Zulip's programs need queues that behave exactly like Zulip's. F3 has no live
  updates.
- **User ids are integers.** Gidora's are text, but Zulip's API sends integers.
  Changing that now is cheap, and later it isn't. Group ids are integers too.
- **One first migration, `0001_accounts.sql`,** written from the final state of
  Gidora's account, group, sign-in, email, file-storage and audit tables.
  Gidora's own numbers mean nothing here.
- **One organization on each server,** as the roadmap says.
- **Whisperwell's own operations live under `/whisperwell/1/`,** so they never
  collide with Zulip's `/api/v1/` and `/json/`. Where Zulip has an operation for
  the same thing, F4 and U1 replace ours.
- **Settings are named `WHISPERWELL_…`.** The command is `whisperwell`.
- **The app shell** has a narrow top bar with the name, language, theme and
  account menu, a sidebar with an empty "Channels" list, and an empty main area.
  W1 and W3 fill them.

```text
+--------------------------------------------------------------+
| Whisperwell                              [theme] [Ada Bello v]|
+----------------+---------------------------------------------+
| CHANNELS       |                                             |
| No channels    |            Nothing here yet                 |
| yet            |      Channels and messages come next.       |
|                |                                             |
| Administration |                                             |
+----------------+---------------------------------------------+
```

- **People, groups, sign-in and email settings** open in the almost full-screen
  dialog of the [UI/UX guidelines](../../agents.md#uiux-guidelines), with tabs.
  Creating and editing open a small one. Gidora uses pages for these, so this is
  the largest change to the web code.

## Tests

- Gidora's tests come with the code they cover, and are changed with it.
- New ones: the first migration on an empty database; every operation answers 401
  without a session and 403 to a member where only administrators may use it; the
  dialogs close by their X or an action and not by a click outside.
- One browser test starts the server, signs in and sees the empty app. Another
  signs in through a test OpenID Connect provider.
- A CI job starts Docker Compose, adds a user and signs in.
- A check fails if `gidora`, `jira` or `sprint` appears in code, texts or
  settings, outside `NOTICE`, `docs/` and the notes on where a file came from.
- The full suite runs in GitHub Actions, each job under 15 minutes.

## Order of work

1. Go module, store, first migration, `httpapi`, health check, and CI for Go.
2. Mail, audit, pictures, outbound, S3 and file storage.
3. Sessions, passwords and limits, then OpenID Connect and provider groups.
4. People and groups.
5. Contract and generated types under `/whisperwell/1/`.
6. Web: components, languages, sign-in, app shell, then administration dialogs.
7. Dockerfile, Compose, browser tests, and the check for leftovers.

It is one pull request with a commit for each step, because the parts don't run
on their own.

## Known gaps afterwards

- No SCIM, avatars or live updates.
- No release pipeline: L1.

## Changes while building

- `pictures` was left out. In Gidora it only makes the addresses of avatars, so
  it comes with avatars in U3.
- `GET /whisperwell/1/me` was added, so that programs with an API token can see
  whose it is. F4 brings Zulip's own operation for that.
- The large dialogs have addresses (`/account`, `/administration/groups`), so a
  reload or the back button works. Closing one goes back to the page below it.
- Lists of people have numbered pages of 25 instead of Gidora's "Show more", as
  the UI/UX guidelines ask.
- The five required languages (English, German, French, Brazilian Portuguese,
  Hebrew) have every text. The other 26 show English for the ten new ones.
- Browser tests run in a desktop browser, with a narrow window for the layout.
  Phones come with P1.

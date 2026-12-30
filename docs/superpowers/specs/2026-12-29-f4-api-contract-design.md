# F4: API contract from Zulip

Design for [F4](../../paths/f4-api-contract.md), issue [#6](https://github.com/occupysaas/whisperwell/issues/6). Approved by the maintainer on 2026-12-29.

Codex reviewed the first draft against Zulip's files. Its nine findings are
answered here.

## Intent

Whisperwell answers Zulip's API, so that programs written for Zulip work and F5
can compare us with a real server. F4 turns Zulip's own description of that API
into the contract that every later item builds against. It builds no feature
beyond `GET /server_settings`, which tells a program what it is talking to.

## Source

`zerver/openapi/zulip.yaml` at the commit in [upstream.md](../../upstream.md):
32,000 lines, 167 operations, 91 forms of event in 49 types, Apache-2.0. Which
address serves an operation comes from `zproject/urls.py`.

## Approaches

| | How | Trade-off |
|---|---|---|
| **1. A script takes the chosen operations** (chosen) | The YAML stays unchanged in the repository, with its notice. A list names each operation and its roadmap item. The script writes `api/openapi.json` | The same way as Gidora. Moving the pinned version shows exactly what changed |
| 2. Write the contract by hand | Copy what each item needs, when it needs it | Small errors would go unnoticed until a program breaks |
| 3. Take all 167 | No list | Types and mock answers for things that 0.1.0 doesn't do |

## Which operations are in 0.1.0

114 of the 167. Each belongs to the item that builds it:

| Item | Operations | Item | Operations |
|---|---|---|---|
| F4 Server settings | 1 | M5 Unread counts and flags | 8 |
| U1 People and groups | 25 | M6 Edit, move and delete | 4 |
| U2 Sign-in | 2 | M7 Search | 1 |
| U3 Profiles and settings | 19 | M8 Reactions, emoji, files | 10 |
| M1 Channels | 20 | N1 Notifications | 3 |
| M2 Messages and topics | 4 | B1 Bots | 2 |
| M3 Formatting | 6 | D1 Keeping and exporting | 4 |
| M4 Live events | 5 | | |

The other 53:

| Left out | Operations | Why |
|---|---|---|
| Drafts, saved snippets, scheduled messages, reminders | 15 | M10, after 0.1.0. W2 keeps drafts in the browser |
| Phone push | 10 | P3, after 0.1.0 |
| Video calls | 5 | B4, after 0.1.0 |
| Bot storage | 3 | For Zulip's own bots that run on the server |
| Navigation views | 4 | W3 leaves out custom layouts |
| Email domains | 4 | Our sign-in settings already decide this |
| Code playgrounds, reporting a message, the welcome bot, a channel's email address, deactivating the organization | 6 | No item asks for them |
| Signing in with JWT, and development logins | 3 | JWT isn't planned. The others must never be on a real server |
| Entries that only document something | 3 | They aren't operations |

An operation can serve more than one item. `GET /messages` belongs to M2, and M7
adds search to it. The list names both.

Some operations that Zulip's own web app uses aren't in the YAML, such as
creating a bot (`POST /bots`, B1), changing the organization (`PATCH /realm`,
W4) and voting in a poll (`POST /submessage`, M3). The item that needs one adds it by hand to `api/overlay.json`, with its place in
`zproject/urls.py`. F4 adds none.

## Decisions

- **Report Zulip 13.5 and feature level 517.** Programs choose what to send by
  this number, and our contract is that version. By Zulip's definition the level
  also promises every older feature, and we leave some out. No honest number
  exists: scheduled messages came with level 173, and Zulip's phone app refuses
  servers below 277. So we report 517 and list every gap in the coverage page.
  A program that offers a missing feature gets the answer below. A field of our
  own, `whisperwell_version`, says what the server really is.
- **Operations that we don't have answer 404** in Zulip's error form, with the
  code `NOT_SUPPORTED` and a message that names the operation. A 5xx answer would
  make programs try again and again. This code is ours, so it's in the contract and in
  `docs/compat/decisions.md`. An address that Zulip doesn't have either gets 404 with
  `BAD_REQUEST`, and a missing message or channel gets whatever Zulip answers.
- **Each operation says which address serves it and who may call it.** The list
  has a column for it, taken from `zproject/urls.py`:

  | Address | Who | Which operations |
  |---|---|---|
  | `/api/v1/` only | anyone | `server_settings`, `fetch_api_key` |
  | `/api/v1/` only | an API key | making a new API key |
  | `/json/` only | a session, and the password again | `fetch_api_key` for the browser |
  | both | an API key at `/api/v1/`, a session at `/json/` | everything else |

  A session alone must never get or replace an API key. `/json/` accepts only
  requests from our own pages, as `/whisperwell/1/` does now.
- **Requests as Zulip sends them.** The YAML says how each value travels: in the
  address, as a form field, as JSON inside either of them, or as an uploaded
  file. The script keeps that in the contract. One reader on the server and one
  sender in the web app follow it, and both are tested with the same examples. Fields that an
  operation doesn't know are named in `ignored_parameters_unsupported`, as in Zulip.
- **Our own operations stay** under `/whisperwell/1/`, with their own sign-in
  rules. They move from `api/openapi.json`, which becomes a generated file, to
  `api/whisperwell.json`. The script joins both, writes Zulip's paths in full,
  and stops if two operations or components share a name. U1 and U2 replace the
  ones that Zulip has too.
- **Events keep all 91 forms** in the contract. M4 decides which are sent when.

## What gets built

1. `api/upstream/zulip.yaml`, unchanged, and a check that its hash is the pinned one.
2. `api/operations.json`: all 167 by method and path, each with its items, its
   address and who may call it, or the reason it's left out. `api/extract.mjs` fails on an
   unknown or unlisted operation and on a missing component.
3. `api/whisperwell.json` and `api/overlay.json`, then `api/openapi.json` from everything, and the Go and TypeScript types from it.
4. `internal/zulipapi`: reading requests, answers and errors in Zulip's form,
   the 404 for what we don't have, and `GET /server_settings`.
5. `web/mock`: a small mock server that checks requests against the contract and
   answers with the YAML's examples. For `server_settings` it uses a file that
   the server's test uses too, because Zulip's example names another version.
   Each later item adds real behavior.
6. `docs/compat/decisions.md` with the differences above, and
   `docs/compat/coverage.md`, written by the script: each operation, its item and its state.

## Tests

- The script gives the same file twice, and CI fails if a generated file is out of date.
- Every operation in the contract is either built or answers `NOT_SUPPORTED`.
  None gives 500 or an HTML page.
- `server_settings` answers without any sign-in.
- `/json/` refuses requests from other sites, and an API key doesn't work there.
- For each operation: the wrong address and the wrong way to sign in are refused.
  A session can't make a new API key.
- A search filter, a list of recipients and a file arrive as they were sent.
- Zulip's Python library (`zulip` on PyPI, Apache-2.0), unchanged, reads our
  server settings in CI. The maintainer allowed installing it. PORTING.md doesn't list its
  repository, so nobody reads or adapts its code without the maintainer's permission.
- The mock's answers match the contract.

## Known gaps afterwards

- Nearly every operation still answers `NOT_SUPPORTED`. The coverage page shows which.
- Nobody has compared us with a real Zulip yet. That is F5.

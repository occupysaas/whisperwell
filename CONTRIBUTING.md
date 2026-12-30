# Contributing to Whisperwell

## Before you start

1. Read [PORTING.md](PORTING.md). Every contribution must follow it.
2. Pick a free item from the [roadmap](docs/paths/README.md) and comment
   `claiming` on its issue. Wait for the maintainer to add `claimed`.
3. For a bug, comment on its issue. For anything else substantial, open an
   issue first.

## Rules

- **One roadmap item or one bug per pull request.**
- **Say where ported code came from.** See [Ported files](#ported-files).
- **Tests are required.** New behavior comes with a test that fails without it.
  Anything that reads data also has a test with someone who isn't allowed.
- **The full test suite runs in GitHub Actions, not on your computer.** Open a
  draft pull request to run it. Running a few tests, formatting, type checks and
  builds locally is fine.
- **Every test job finishes within 15 minutes.** Split a job that grows past
  that; never drop a test to save time.
- **No required test measures time**, and none may fail because a machine was
  slow. Wait for an event, not for a fixed time. Performance tests are optional
  and started by hand.
- **All interface text is translatable**, and every screen works by keyboard.
- **Interface work follows** the [UI/UX guidelines](docs/agents.md#uiux-guidelines).
- **Dependencies** follow the licence rules in [PORTING.md](PORTING.md#dependencies).
- **No secrets or real data** in code, issues, logs or AI sessions. Use made-up
  people and messages.

## Ported files

Zulip's code may be read, translated and adapted at the version in
[docs/upstream.md](docs/upstream.md). A file that is translated or adapted from it
starts with this notice, in the comment style of its language:

```text
Adapted from Zulip: <original path>, commit <hash>.
Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
Licensed under the Apache License, Version 2.0. Changed for Whisperwell: <what changed>.
```

If the original file has a copyright notice of its own, keep that too.

Slack's products are different: only its MIT-licensed repositories may be copied
from. Its public documentation may be read, not copied.

## Working on an item

1. Read its brief in [docs/paths](docs/paths/README.md).
2. Settle the brief's open decisions in a short design in
   `docs/superpowers/specs/`, and get the maintainer's agreement before building.
3. Work on a branch named after the brief.
4. Open a pull request that says `Closes #<issue>` and fill in the template.

People working with AI agents also read [Working with agents](docs/agents.md).

## Changing the API contract

Zulip's API is the contract. Its sources are in `api/`:

| File | What it's for |
|---|---|
| `upstream/zulip.yaml` | Zulip's own description. Never edit it |
| `operations.json` | Each of Zulip's operations, with its roadmap item or why it's left out |
| `overlay.json` | What Zulip's description lacks: operations that only its web app uses, and our fields. Write where in `zproject/urls.py` an operation is, as its `x-source` |
| `whisperwell.json` | Our own operations, below `/whisperwell/1/` |
| `built.txt` | The operations that work |

Then run `npm ci && npm run generate` in `api/`. It writes `openapi.json`, the
types, the mock server's examples and
[the list of what works](docs/compat/coverage.md). CI fails if they are out of
date. Differences from Zulip go in [docs/compat/decisions.md](docs/compat/decisions.md).

To build an operation, register its ID in `registerZulip` in
`internal/server/server.go`, read its values with `Call.Read`, and add the ID to
`built.txt`. The web app calls it with `zulip()` from `web/src/api/zulip.ts`.

## Comparing with a real Zulip

`test/parity` asks Whisperwell and a real Zulip the same questions.
[The page](docs/compat/parity.md) shows the result. Zulip's answers are saved in
`test/parity/answers`, so `go test ./test/parity` needs only PostgreSQL.

Each item adds the cases for its area **before** it builds the answers:

1. Read Zulip's own tests for the area, and write cases like those in
   `test/parity/cases_access.go`. A new file starts with [the notice](#ported-files).
2. Start Zulip with `test/parity/zulip.sh start`. It needs Docker, or Podman with
   `CONTAINERS=podman`, and 4 GB of memory.
3. Save its answers with `go run ./test/parity/record`, and read them.
4. Run `go generate ./test/parity`, then stop Zulip with `test/parity/zulip.sh stop`.

If an answer has an identifier, a time or a secret that the tool doesn't know, the
case fails and says where. Add it to the tables in `test/parity/clean.go`. A
difference that we want goes in `test/parity/differences.json`, with its reason,
and in [decisions.md](docs/compat/decisions.md).

## Licence and sign-off

Whisperwell is licensed under the [Apache License 2.0](LICENSE), and
contributions are accepted under the same terms. Sign off every commit with
`git commit -s` to certify the
[Developer Certificate of Origin 1.1](https://developercertificate.org/).

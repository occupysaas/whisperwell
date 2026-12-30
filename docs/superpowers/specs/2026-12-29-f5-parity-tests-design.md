# F5: Compare with a real Zulip server

Design for [F5](../../paths/f5-parity-tests.md), issue [#7](https://github.com/occupysaas/whisperwell/issues/7). Waiting for the maintainer's approval.

## Intent

Zulip's description of its API doesn't say everything: exact messages of errors,
the order of lists, which events follow a change. F5 asks a real Zulip 13.5 and
Whisperwell the same questions and shows each difference. Every later item adds
the questions for its own area before it builds the answers.

F5 builds the tool and the first area: server settings, ways to sign in to the
API, and errors. Nearly everything else still answers `NOT_SUPPORTED`.

## Approaches

| | How | Trade-off |
|---|---|---|
| **1. Save Zulip's answers, and check them against a real one in CI** (chosen) | Cases run against Whisperwell and are compared with answers saved in the repository. A CI job runs the same cases on a real Zulip and fails if a saved answer is no longer true | Nobody needs Zulip on their computer. A changed answer shows in the pull request |
| 2. Always ask both | No saved answers | Every run needs a 1 GB image and 4 GB of memory. A developer can't check one case quickly |
| 3. Run Zulip's own tests against us | No cases to write | Not possible: they reach into Zulip's Python code and database, and call its server inside the same program |

## How it works

- **A case is a Go function** in `test/parity`. It sends requests as made-up
  people and doesn't know which server answers. The runner writes down each
  request and answer. A case names the test of Zulip it was made from, and the
  file starts with the usual notice.
- **Every case starts with an organization of its own**, with the same people
  and roles. On Zulip that is a new realm, made by one script for all cases at
  once with Zulip's own management code. On Whisperwell it's a new database.
- **Saved answers** are in `test/parity/answers/<area>/<case>.json`, after the
  replacements below. `go run ./test/parity/record` writes them from a real Zulip.
- **Events:** a case opens event queues for some people, makes changes, and
  reads until an agreed last event has come. The order within one queue counts. There
  is no order between queues, and heartbeats are left out. No case waits for
  a fixed time.

## What is ignored

Decided here, in one table in the code. A value is **replaced**, not removed, so
a missing or extra field still shows.

| Value | What happens |
|---|---|
| Identifiers of people, messages, channels, groups, files and queues | Each becomes a name, such as `message 1`, in the order it first appears. The same identifier must be the same name everywhere in a case |
| Times | Become `time`, after a check that they are within the run, and in seconds where Zulip uses seconds |
| Keys, tokens and random parts of file addresses | Become `secret`, after a check of their form |
| The server's address and the realm's name in it | Become `site` |
| Order of a list | Counts, except in the lists that the table names as sets |
| Version fields of our own | Left out |

Everything else counts: status, code, text of errors, types, `null` against missing, and
the headers `Allow`, `WWW-Authenticate` and `Retry-After` (its presence).

## Differences that we want

`test/parity/differences.json` lists them: the case, the place in the answer, our
value and the reason. Each also has a row in `docs/compat/decisions.md`. **An entry that no longer differs
fails**, so the list can't grow old.

A case for an operation that isn't in `api/built.txt` counts as "not yet", if
it answers `NOT_SUPPORTED`. Once the operation is listed there, the case must
pass. So an item can't call an operation done while its cases fail.

## The page

`docs/compat/parity.md`, written by the runner: for each area the cases that are
the same, differ on purpose, or aren't there yet. It also says how many tests are in the
Zulip files that belong to the area and how many of them have a case. Many need none,
because they test Zulip's inside. The page says that instead of
showing a percentage that looks like a grade.

## The real Zulip in CI

- The official image `ghcr.io/zulip/zulip-server:13.5-0`, by digest, with the
  services it needs. CI only runs it. Whisperwell doesn't ship any of it.
- In a job of its own, beside the others. It runs on every pull request that
  changes `test/parity`, `api/` or `internal/`, and by hand. It must stay under
  15 minutes; if it doesn't, the areas are split over several jobs.
- No email, push or internet access for the test server, and no rate limits except in the
  cases about them.
- Zulip listens under several names, one for each realm. The runner sends the
  name in the `Host` header, so nothing needs DNS.

## The first area

- Server settings, with and without a key, and an unknown value.
- Missing, wrong and malformed keys, a key of someone who is deactivated, a session
  at `/api/v1/`, a key at `/json/`.
- An unknown address, a wrong method, a missing value, wrong types.
- One case that sends a message and reads its event. Only Zulip answers it for
  now. It proves that saving events works before M2 and M4 need it.

## Tests of the tool itself

- Each replacement: a changed type, a missing field, a swapped identifier and a
  wrong order are still found.
- A listed difference that is gone fails. A new difference fails.
- An operation in `built.txt` that answers `NOT_SUPPORTED` fails.
- Saving twice from the real server gives the same files.

## Not decided by F5

- Which cases each area needs. Each item's own design says so.
- Moving to a newer Zulip. D2 watches for that, and saving again shows what changed.
- Load and speed.

## Needs the maintainer's permission

PORTING.md lists the repository `zulip/zulip`. It doesn't list the server image,
nor the repository `zulip/docker-zulip` (Apache-2.0) that explains its settings.

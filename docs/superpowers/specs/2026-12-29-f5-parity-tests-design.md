# F5: Compare with a real Zulip server

Design for [F5](../../paths/f5-parity-tests.md), issue [#7](https://github.com/occupysaas/whisperwell/issues/7). Approved by the maintainer on 2026-12-29.

Codex reviewed the first draft against Zulip's files. Its ten findings are
answered here.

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
- **Keys and sessions** come from the server that is asked, because the two have
  different forms. A case says "a wrong key of the right form", and each side makes its own.
- **Events:** a case opens event queues for some people, makes changes, and reads
  at the points that it names. Zulip joins some events that wait in a queue, so
  the moment of reading is part of the case. At each point the case marks the
  end: it makes a harmless change that everyone with a queue hears about, and
  reads until each queue has it. So a missing event, one too many, and "this
  person hears nothing" all show. If the mark doesn't come within 30 seconds, the
  case fails. Heartbeats are left out. The order within a queue counts, and
  there is none between queues.

## What is ignored

Decided here, in one table in the code. A value is **replaced**, not removed, so
a missing or extra field still shows.

| Value | What happens |
|---|---|
| Identifiers | People, groups and channels of the start get their names before the case begins, such as `Mei`. What a case creates gets the name that the case gives it, such as `first message`. An identifier without a name fails the case, and so does a name with two identifiers |
| Times | Become `time`. The table says for each field what holds: within the case, before it (such as when the server or an account began), or equal to another one. Seconds and milliseconds are told apart |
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

**Not there yet:** a request in a case can say that it waits for an operation. Only
that request may answer `NOT_SUPPORTED`, and only until the operation is in
`api/built.txt`. The rest of the case doesn't run then. Cases about signing in and
addresses never wait: they must pass now, whether the operation is built or not.
So an item can't call an operation done while its cases fail, and a hole in the
sign-in check can't pass as "not yet".

## The page

`docs/compat/parity.md`, written by the runner: for each area the cases that are
the same, differ on purpose, or aren't there yet. Each case has a sentence that
says what it shows, and the tests of Zulip that it comes from. Each area lists what
it leaves out on purpose. There is no percentage: many of Zulip's tests check
several things or only its inside, so a count would say little.

## The real Zulip in CI

- The official image `ghcr.io/zulip/zulip-server:13.5-0`, by digest, with the
  services it needs. CI only runs it. Whisperwell doesn't ship any of it.
- In a job of its own, beside the others. It runs on every pull request that
  changes `test/parity`, `api/` or `internal/`, and by hand. It must stay under
  15 minutes; if it doesn't, the areas are split over several jobs.
- No email, push or internet access (the script checks this) for the test server, and no rate limits except in the
  cases about them.
- Zulip listens under several names, one for each realm. The runner sends the
  name in the `Host` header, so nothing needs DNS.

## The first area

These must pass now:

- Server settings, with and without a key, and with a value it doesn't know.
- No key, a malformed header, a malformed key, a wrong key of the right form, and
  the key of someone who is deactivated.
- A session at `/api/v1/`, and a key at `/json/`.
- An unknown address and a wrong method.

These are saved from Zulip and wait for their operations:

- A missing value and wrong types, for M2. F4's own tests check the texts until then.
- Mei sends Noam a direct message, and Noam's queue gets it, for M2 and M4. It asks only for
  events about messages, and it proves that saving events works.

Differences that we already know, and list from the start:

| Where | Zulip | Whisperwell |
|---|---|---|
| `WWW-Authenticate` | `realm="zulip"` | `realm="whisperwell"`: Zulip's name isn't our brand |
| An unknown address | May be a page | Always JSON. The status counts, and a page is saved as `a page` |
| Server settings | The realm's name and icon, and its ways to sign in | Ours |
| A deactivated person's key | "Account is deactivated" | "Invalid API key": deactivating someone deletes their keys |

If a case finds a difference that isn't wanted, F5 fixes it.

## Tests of the tool itself

- Each replacement: a changed type, a missing field, two people swapped, a list in
  the wrong order and a time outside its limits are still found.
- An event too many, one missing, and a mark that never comes all fail.
- A listed difference that is gone fails. A new difference fails.
- An operation in `built.txt` that answers `NOT_SUPPORTED` fails, and so does a
  request that isn't marked as waiting.
- Saving twice from the real server gives the same files.

## Known limits

- The tool sees whether an identifier is always the same and whether two are different. It
  can't see that a server uses a wrong one everywhere.
- In a case that waits for an operation, a listed difference for "any" request isn't
  reported as gone. It is once the whole case runs.

## Not decided by F5

- Which cases each area needs. Each item's own design says so.
- Moving to a newer Zulip. D2 watches for that, and saving again shows what changed.
- Load and speed.

## Sources

The maintainer allowed running Zulip's official server image for testing, and reading
the repository `zulip/docker-zulip` (Apache-2.0), which explains its settings.
PORTING.md doesn't list them.

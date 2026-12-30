# L1: Release pipeline

Design for [L1](../../paths/l1-release-pipeline.md), issue [#45](https://github.com/occupysaas/whisperwell/issues/45). Approved by the maintainer on 2026-12-30.

Codex reviewed the first draft against Gidora's files. Its eight findings are answered here.

## Intent

A release has to be easy to make, hard to make by accident, and possible to
check. Whoever runs Whisperwell has to be able to install it, copy its data,
upgrade it and bring the copy back. Gidora has all of this and has made five
releases with it, so L1 takes it over. It changes the names and some of the steps.

L1 publishes nothing. The first release is L3's.

## The decision: how 0.1.0 can be installed

| Way | 0.1.0 | Why |
|---|---|---|
| Docker Compose, with our image and PostgreSQL | **Yes, the one we recommend** | One file, tried by CI |
| The program for Linux (amd64 and arm64), with a PostgreSQL of your own | **Yes** | For people without containers. One file, with the web app in it |
| The program for macOS and Windows | No | Nobody runs a team's server there, and each needs its own instructions. Compose works on both to try it |
| Kubernetes, packages for Linux distributions | No | Each needs care for as long as we offer it. The image can be used anywhere |

## Approaches

| | How | Trade-off |
|---|---|---|
| **1. Gidora's workflow, copied and changed** (chosen) | A tag starts it, it tests and builds, waits for the maintainer, then publishes | Known to work. Two copies to keep in step, which `docs/siblings.md` already asks for |
| 2. One workflow that both repositories call | No copy | A change for one can break the release of the other, and it runs with the right to publish |
| 3. GoReleaser | Less script | Another program with the right to publish. It would replace about 40 lines |

## How a release is made

1. A pull request adds the version's part to `CHANGELOG.md`.
2. The maintainer pushes a tag such as `v0.1.0`. The workflow checks that the tag
   is a version, its commit is on `main`, the changelog has a part for it, **and neither the registry nor GitHub has this version**.
3. It runs all of CI, the comparison with the real Zulip (F5) and the security checks. It builds the
   archives and **the image for both processors, and tries both images**: each on its own kind of computer, with
   `compose.yaml` in an empty folder, as someone who installs it does. These jobs can't write anything outside the run.
4. **It waits for the maintainer to approve.** Nothing is public before that.
5. It publishes **what it built in step 3, without building again**: the image `ghcr.io/occupysaas/whisperwell:0.1.0`,
   never `latest`, with the digest that was tested, and the release with the archives, `compose.yaml` and `SHA256SUMS`.

Just before publishing, it checks again that the tag points to the commit that was tested, and that nobody published the version meanwhile.

**The approval is on the job that publishes**, not on one before it, so that job never gets its rights without it. A job at the
start asks GitHub for the settings of the environment `production`. It stops unless the maintainer is the only reviewer and
administrators can't skip the approval, and also if it gets no answer. The settings could change after that, so the first step
of the publishing job asks GitHub whether the maintainer approved this very run, and stops if not.

**The publishing job runs none of the repository's code.** The release's text is written before the approval, and the job only
uploads files. Only one release runs at a time, so two can't publish the same version together.

**If publishing stops halfway**, running that job again finishes it from the same files. An image that is there already
counts only if its digest is the tested one, and a draft of the release only if its files have the tested checksums; missing ones are added. Anything else stops the job. A version that is out is never replaced.

**Signed** means GitHub's build attestations, as in Gidora: a proof that this workflow built
this file from this commit, for the image, `compose.yaml` and each archive. `gh attestation verify` checks it, and the README
names `release.yml` in that command (`--signer-workflow`), so a file from any other workflow fails. There is no key that we could lose.

## Checks for known problems

`security.yml` runs each week, when dependencies change on `main`, and before a release, which it stops:
`govulncheck` for Go, `npm audit` for the web app, and `zizmor` for the workflows. It doesn't stop pull requests. Gidora's random-input tests come with the parts that they test, not now.

## Install, upgrade, copy and restore

The README and the release's text describe each from beginning to end, and CI does what they say.

- **Install with Compose:** `compose.yaml` from the release, `WHISPERWELL_VERSION` in `.env`, start, `add-user -admin`.
- **Install the program:** check the archive's proof, unpack it, make a database, set `WHISPERWELL_DATABASE_URL`, `add-user -admin`,
  start it. With an example of a systemd service.
- **Upgrade:** stop Whisperwell **first**, then copy the database, then start the new version. What someone writes after the
  copy would be lost on the way back. An older version refuses a newer database, so going back means bringing the copy back.
- **Restore beside the old one.** `compose.yaml` names its project, so a second folder would meet the same volumes. The steps use another
  project name (`-p`) and port, bring the copy back there, sign in, run `check-files`, and only then switch over. The old one stays until
  someone deletes it. **No step deletes volumes.** With a bucket, the restored server gets a copy of the bucket, not the same one: two servers
  on one bucket would delete each other's files.
- **Copy a bucket after the database**, as in Gidora.

`scripts/smoke-restore.sh` fills a server, copies the database, brings it back beside the first, and asks both the same questions.

`scripts/smoke-upgrade.sh` starts a published release, fills it and upgrades it. It needs a release to start from. **L3 writes it**, right after
`v0.1.0-rc.1`, which is the first to start from, and 0.1.0 isn't approved without it. L1 adds that line to L3's brief. Until then
nothing tries an upgrade of the whole server. U1 brings the first test that upgrades an older database.

## What changes

| File | From Gidora | Changes |
|---|---|---|
| `.github/workflows/release.yml` | the same | Written anew where the steps above differ |
| `.github/workflows/security.yml` | the same | Without the random-input tests |
| `.github/workflows/ci.yml`, `parity.yml` | | Can be called by another workflow |
| `.github/release-docker.md`, `scripts/release-text.sh`, `scripts/build-release.sh` | the same | Linux only. The text is new: Gidora's starts a demo that we don't have |
| `scripts/smoke-restore.sh` | new | |
| `RELEASING.md`, `CHANGELOG.md`, README, `SECURITY.md` | the same | As above. A tag that failed is not moved: the next try has the next number. The changelog begins with "Not released yet" |
| `docs/siblings.md` | | The new rows |

`parity.yml` comes with F5 (#50), so **L1 is built after F5 is merged**, although the brief only names F3.

While building it, the part that builds and tries became a workflow of its own,
`package.yml`, and `check-files` turned out to be for buckets only. A release calls `package.yml`, and so do pull requests that change how a release is made. Otherwise the first
release would have been its first run. `actionlint` runs in `ci.yml`.

The brief names a folder `deploy/`. There is nothing to put in it: `compose.yaml` stays at the top, where
Compose looks for it.

## Tests

- `actionlint` and `zizmor` for the workflows.
- `build-release.sh` twice in CI gives the same files, and the program inside prints the version.
- `release-text.sh` fails for a version that the changelog doesn't have.
- The publishing part can't be tried without publishing. The first real use is a preview,
  `v0.1.0-rc.1`, when the maintainer wants one.

## Needed from the maintainer

These are settings on GitHub, so L1 can't bring them in a pull request:

1. An environment `production` with the maintainer as the only required reviewer, without "allow administrators to bypass", for
   tags that start with `v`. **Without it the workflow doesn't wait for anyone**, which is why it checks.
2. A rule for tags that start with `v`: only the maintainer can make them, and nobody can move or delete them.
3. Nobody else gets the right to write to the repository. Someone who has it could push a workflow of their own that publishes an
   image, and no setting above stops that. Contributors use forks, as today.
4. After the first release, making the image public. GitHub starts it as private.

## Decisions for the maintainer

1. Compose and Linux programs are supported in 0.1.0, and nothing else.
2. `SECURITY.md` promises what Gidora's does from 1.0.0 on. For 0.x: only the latest release gets fixes.

## Sources

Gidora at `8df7ac78`. Nothing else.

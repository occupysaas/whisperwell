# D2: Watch Zulip's security fixes

Design for [D2](../../paths/d2-upstream-watch.md), issue [#44](https://github.com/occupysaas/whisperwell/issues/44). Approved by the maintainer on 2026-12-30.

## Intent

Code that we translate from Zulip brings Zulip's mistakes with it. When Zulip fixes one, everyone can read how
it worked. So each fix has to be looked at quickly, by someone who then writes down the answer. Forgetting must be the hard part.

## Approaches

| | How | Trade-off |
|---|---|---|
| **1. A workflow looks each day and opens an issue for each new notice** (chosen) | Reads the list of advisories and releases that Zulip publishes on GitHub, and compares it with `docs/upstream.md` | Nobody has to remember. It decides nothing |
| 2. A reminder each week | No program | A critical fix can wait for a week, and a person has to compare lists |
| 3. The same, and an agent writes the answer | Less work | An answer about security that nobody thought about, from text that a stranger could have written. A person may of course use an agent |

## How it works

- `.github/workflows/upstream.yml` runs each day and by hand. It asks GitHub for `zulip/zulip`'s
  published advisories and its releases, through the public API.
- **A notice is new** if `docs/upstream.md` doesn't name it, and no issue does that this workflow opened with its label. An issue
  that someone else wrote doesn't count, or anyone could silence a notice. The 55 from before our pin are in a list that the program reads, `docs/upstream-before.md`. For each, the workflow opens an
  issue with the label `upstream-security`: the identifier, the severity, the versions with the fix, and the
  link. It doesn't copy the title or the text, which others wrote. Its token can write issues and nothing else.
- **Every release** after 13.5 that the table doesn't name gets an issue too, whatever the order in which rows were added, because a fix can come without an advisory. It
  closes with a row in the table, "no security fix" included.
- If the workflow can't read the list, or finds fewer advisories than before, it fails. GitHub tells whoever last changed the schedule, if their
  own settings ask for that, so it isn't certain that anyone hears of it.
  GitHub also stops timed workflows in a repository where nothing happened for 60 days. The release checklist (L1) therefore asks
  whether the last run is less than two days old.

## Answering

The answer is a pull request that adds a row to `docs/upstream.md`:

| Answer | When | What has to be there |
|---|---|---|
| Doesn't apply | We don't have that part | Which item would bring it. The brief of that item gets a line, so that it isn't ported with the mistake |
| Already right | We have the part without the mistake | The test that shows it. If there is none, the pull request adds it |
| Applies | We have the mistake | A private report as `SECURITY.md` says, and the fix. The row comes when the fix is out |

**An issue in public never says "we have this" before the fix is out.** The issue only names Zulip's notice, which is public.

How soon: critical and high in 2 days, others in 14. These are aims, not promises.

## The decision: who does it when the maintainer is away

Anyone can prepare the answer, and the workflow runs without anybody. But only the maintainer can merge it. So the maintainer
names one more person who may, in `docs/upstream.md`, before 0.1.0. **Until someone is named, nobody stands in**, and `SECURITY.md` says so
honestly: one person maintains this. This doesn't block D2.

## The beginning

Our pin, 13.5, came out after every advisory so far (55, the last from 2026-12-08), so its code has their fixes. They don't get a row each. Their mistakes can still
come back when we write a part anew, so **each item that ports a part reads the advisories about it**, and its design
says which. D2 adds that to the steps in `docs/paths/README.md`, with a list of the 55 by area: sign-in, files, link previews, exports, channels.

U1's design is the first: seven of them are about invitations, bots' roles, deactivation and who sees whom.

One was checked while writing this: [GHSA-gfjf-c5f3-846x](https://github.com/zulip/zulip/security/advisories/GHSA-gfjf-c5f3-846x), where Zulip took an email address as verified when the provider
said so with the text `"false"`. We only take the value `true`, so we don't have the mistake. `TestOIDC` has the
text `"true"` but not `"false"`. D2 adds it.

## Tests

The comparison is a small Go program, `scripts/upstream`, with saved answers of GitHub's API as examples: nothing new, one new, one that
was withdrawn, a release, an empty answer, several pages. In pull requests a separate job runs these tests. It can only read. Only the job on `main` may write issues.

## Decisions for the maintainer

1. A daily check that opens an issue in public for each new notice, without saying whether it applies.
2. Who stands in for you, now or before 0.1.0.

## Sources

Zulip's published advisories and releases on GitHub, which PORTING.md allows. Reading them isn't copying code.

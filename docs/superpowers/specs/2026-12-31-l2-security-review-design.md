# L2: Security review before 0.1.0

Item: [L2](../../paths/l2-security-review.md), issue #46. Settled by Claude on the maintainer's word to
do what it recommends. The maintainer hasn't read this design.

## Decision: who reviews

Grok reads the code, because it didn't write it. Claude, who wrote most of it, judges each finding in
the code, fixes what is real, and adds its own look at addresses without sign-in, webhooks, outgoing
connections and logs. Grok then reads the fixes. It found gaps in two of them. Its usage ended before it could read how
those were closed, so Codex read that for correctness only. The maintainer hasn't reviewed the code, and the
record says so. A paid audit is out of scope.

## Approaches

| Approach | For | Against |
|---|---|---|
| Another model reads everything in parts, and the fixes again (chosen) | Covers all code, and the one who judges isn't the one who reports | Nobody attacks a running server |
| Only scanners | Fast, and can be repeated | They don't know who may read what, where most of our risk is |
| Wait for a person who knows security | The best eyes | There is none yet, and 0.1.0 would wait |

## Rules

- Findings stay private until the pull request that fixes them, as SECURITY.md asks.
- Every finding is fixed with a test where one is possible, or recorded as known.
- The record is [docs/security/review-0.1.0.md](../../security/review-0.1.0.md): what was read, what was
  found, what is left, and what nobody looked at.

## Order

I3, moving our own team, comes before this item in the roadmap. It needs the maintainer and real data.
It doesn't change what the code may do, so the review doesn't wait for it. Code that it still
changes needs a look of its own.

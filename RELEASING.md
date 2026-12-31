# Releasing Whisperwell

Only the maintainer releases. A tag starts the `release` workflow, which tests and
builds everything, tries what it built, and then **waits for the maintainer's
approval**. Nothing is public before that. After it, the workflow publishes the same
files, without building them again.

## Before the first release

These are settings on GitHub. The workflow stops if the first one is missing.

1. **Settings > Environments > New environment:** `production`, with **Required reviewers**: only the maintainer. Turn off
   **Allow administrators to bypass configured protection rules**. Under **Deployment branches and tags** allow only tags like `v*`.
2. **Settings > Rules > Rulesets > New tag ruleset** for `v*`: restrict creations, updates and deletions. Under **Bypass list**
   add only the maintainer's role, or lift the rule for creations while making a tag.
3. Nobody else may write to the repository. Someone who can could push a workflow of their own that publishes an image, and
   nothing above stops that. Contributors use forks.
4. After the first release: **Packages > whisperwell > Package settings > Change visibility > Public**. GitHub starts it as private.

## Steps

1. **Look at the checks.** The last run of `security` passed. The last run of `upstream` passed and is less
   than two days old, and no issue with the label `upstream-security` is open that a release shouldn't go out with.
2. **Choose the version.** `0.2.0` for new features, `0.2.1` for fixes only, and `0.2.0-rc.1` to try things out. Give it a part
   in `CHANGELOG.md` through a pull request, headed `## 0.2.0`. `./scripts/release-text.sh 0.2.0 occupysaas/whisperwell` shows the text of the release.
3. **Tag the merged commit** and push the tag:

   ```bash
   git switch main && git pull
   git tag -a v0.2.0 -m "Whisperwell 0.2.0"
   git push origin v0.2.0
   ```

   The workflow runs all of CI, the comparison with a real Zulip and the security checks. It installs the image on both kinds
   of processor, copies a server and restores it. Then it stops at **publish**, and GitHub sends the maintainer a message.
4. **Look at what it made** if you like. The run's page shows the release's text, and has the files as artifacts for 7 days.
5. **Approve.** On the run's page choose **Review deployments**, tick `production`, then **Approve and deploy**. Choose **Reject** to stop, and nothing is published.
6. **Look at the release.** It has two archives, `compose.yaml` and `SHA256SUMS`. Install it as its text says, and check the proofs.

## If something is wrong

- **A job failed by chance,** such as a lost connection: run the failed jobs again. That is also right if publishing stopped halfway. It adds what is missing, and stops if anything there isn't what was tried.
- **Before approving:** reject, and fix the problem on `main`. Don't move the tag: the next try has the next number, such as `0.2.0-rc.2` or `0.2.1`.
- **After approving:** never replace a version, because someone may have it already. Say what is wrong in its release text, and release a new version.

## Trying the build without a tag

This needs GNU tar and Docker, and changes nothing on GitHub:

```bash
./scripts/build-release.sh 0.2.0-test /tmp/whisperwell-release
./scripts/smoke-compose.sh   # installs it
./scripts/smoke-restore.sh   # copies a server and restores it
./scripts/smoke-upgrade.sh 0.1.0-rc.1   # starts that release, fills it and upgrades it
```

Pull requests that change how a release is made run the workflow `package`, which is this part of a release.

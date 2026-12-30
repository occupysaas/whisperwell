# The Zulip version we port from

| | |
|---|---|
| Version | 13.5, released 2026-12-11 |
| Commit | [`64fa112d55f151116fdddbfc2d11c62925195c46`](https://github.com/zulip/zulip/tree/64fa112d55f151116fdddbfc2d11c62925195c46) |
| API feature level | 517 |

It was the latest release when the port began, so it had the fixes published
until then. Read, translate and compare against this commit, not Zulip's `main`.

We don't follow Zulip's new features. Moving the pin is the maintainer's
decision, in a pull request of its own.

## Zulip's security notices

Code that we translate brings Zulip's mistakes with it. When Zulip fixes one, everyone
can read how it worked, so each fix gets an answer here soon.

The workflow `upstream` looks each day for notices and releases of Zulip that this page
doesn't name, and opens an issue with the label `upstream-security` for each. It decides
nothing. [The ones from before our version](upstream-before.md) are in a list of their own.

GitHub stops timed workflows in a repository where nothing happened for 60 days, and it isn't certain that anyone hears
when one fails. So no release goes out unless its last run passed and is less than two days old,
as [RELEASING.md](../RELEASING.md) says.

### Answering

The answer is a pull request that adds a row below and closes the issue.

| Answer | When | What has to be there |
|---|---|---|
| Doesn't apply | We don't have that part | Which item would bring it. Its brief gets a line, so that it isn't ported with the mistake |
| Already right | We have the part without the mistake | The test that shows it. If there is none, the pull request adds it |
| Applies | We have the mistake | A private report as [SECURITY.md](../SECURITY.md) says, and the fix. The row comes when the fix is out |
| No security fix | A release without one | Nothing more |
| Withdrawn | Zulip took its notice back | Nothing more |

**Never say in public that we have a mistake before its fix is out**, also not in the issue. It only names Zulip's notice.

Critical and high ones within 2 days, others within 14. These are aims, not promises.

Anyone can prepare an answer, and only the maintainer merges it. **Nobody stands in
for the maintainer yet.** The name of whoever does goes here before 0.1.0.

### Answers

The first column names what a row answers; another notice that a row mentions isn't answered by it.

| Notice or release | Date | Answer | Details |
|---|---|---|---|

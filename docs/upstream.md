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

## Security releases checked

Item [D2](paths/d2-upstream-watch.md) checks every Zulip security release after
the pinned one and records the answer here.

| Release | Date | Does it apply to us? | What we did |
|---|---|---|---|

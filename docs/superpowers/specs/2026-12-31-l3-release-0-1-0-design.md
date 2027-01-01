# L3: Release 0.1.0

Item: [L3](../../paths/l3-release-0-1-0.md), issue #47. Settled by Claude on the maintainer's word to do what it
recommends. The maintainer hasn't read this design.

## Decision: what has to be true before the release

1. Every item that 0.1.0 needs is merged, except for I3, if the maintainer decides that it can follow.
2. All checks of the commit pass, and so do the release workflow's own: installing, copying, restoring, and the upgrade
   from 0.1.0-rc.1.
3. No known security problem of high or medium severity is open. Someone other than the author has read the last
   security fixes for security.
4. The README, the known gaps and the changelog say what is missing. All keep "not ready for production", as the
   maintainer asked.
5. The maintainer approves the release. Nobody else can.

## Approaches

| Approach | For | Against |
|---|---|---|
| Release 0.1.0 as "not ready for production" (chosen, by the maintainer) | People can try it and say what they miss | Some will use it for real anyway |
| Wait until a team has used it | We could promise more | I3 needs the maintainer's own time, and others see nothing new until then |

## What this item brings

- `docs/known-gaps.md`, and an example for HTTPS in the README, tried with Caddy in containers.
- The changelog's part for 0.1.0, which becomes the release's text.
- `scripts/smoke-upgrade.sh` came earlier.

The release and the announcement are the maintainer's: see [RELEASING.md](../../../RELEASING.md).

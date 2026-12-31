# B4: Voice and video calls

Issue: [#35](https://github.com/occupysaas/whisperwell/issues/35)

- **Area:** Bots and suite
- **Size:** Medium
- **Needs:** [W2](w2-compose.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Start and join a voice or video call from a conversation, inside the web app, with
  [LiveKit](https://github.com/livekit/livekit) as the video server.

## Out of scope

- Building a video server.

## Code areas

- `internal/calls`

## Decided

- The video server is LiveKit, self-hosted (the maintainer, 2026-12-31). Its server, its
  browser client (`livekit-client`) and its Go SDK are under Apache-2.0. Keep their notices.

## Decisions needed

- Whether LiveKit runs as a container beside Whisperwell or inside our program. Recommended:
  a container that is optional in our Compose file. It needs ports of its own for sound and
  video (UDP, and TCP as a fallback), and can then be updated and restarted by itself.
- Whether to use [LiveKit's Go SDK](https://pkg.go.dev/github.com/livekit/server-sdk-go/v2@v2.20.1).
  Recommended: not at first. It brings a long list of packages, a whole WebRTC stack among
  them. To let someone into a call, our server only has to sign a short-lived token (a JWT
  with HMAC-SHA256), and LiveKit's room service can be called over HTTP.
- Who may start a call, and what happens to a call when someone loses access to the
  conversation: tokens that were handed out have to stop working.
- Which STUN and TURN servers browsers use. LiveKit's default for STUN is Google's public
  servers, which would tell Google the addresses of people in calls. LiveKit has a TURN
  server built in.
- How Zulip's `create-…-video-call` operations and its Jitsi setting answer.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-b4-calls-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-b4-calls.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `b4-calls`. The pull request says `Closes #35`.

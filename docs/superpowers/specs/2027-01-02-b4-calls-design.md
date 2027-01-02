# B4: Voice and video calls

Design for [B4](../../paths/b4-calls.md), issue #35.

**Status:** written and settled by Claude under the maintainer's standing permission (2027-01-02). The maintainer chose LiveKit and hasn't read the rest yet.

## Intent

People in a conversation can talk to each other, with or without a camera, without leaving the web app and without another company's server. Who doesn't want calls
runs nothing extra and sees no button.

**Not part of this:** recording, telephones, calls with people who have no account, a ringing phone while the app is closed, and calls in the Slack interface.

## Where LiveKit runs

| Choice | |
|---|---|
| Inside our program | One thing to run, but a whole WebRTC stack in our server. Each update of ours would end all calls |
| LiveKit's own cloud | Nothing to run, but another company hears who talks to whom |
| **A container beside ours, optional in the Compose file** (chosen) | About 100 MB more to download, and it's updated by itself |

It's started with the Compose profile `calls`. Its key is made up at the first start, like the database's password. Calls need two open ports for sound and pictures: 7882 (UDP), and 7881 (TCP) where UDP
is blocked. Whoever runs the server gives the address at which others reach it, `WHISPERWELL_CALLS_IP`, so LiveKit doesn't have to ask an outside server for it.

## How a browser gets in

**LiveKit's own port stays closed to the outside.** The browser connects to our server, which checks the session and the access to the conversation and then passes the connection on. So:

- a token that was handed out is worth nothing by itself: each connection, also a new one after an interruption, is checked again;
- there's no second address, certificate or exception in the browser's rules for our page;
- only joining is passed on. LiveKit's operations for administration can't be reached.

Sound and pictures go straight between the browser and LiveKit, encrypted on the way. LiveKit itself can hear them, so they aren't encrypted from end to end, and the guide says so.

Our server signs tokens itself (HMAC-SHA256) and calls LiveKit's room service over HTTP. LiveKit's Go SDK isn't needed. Tried on 2027-01-02 with LiveKit 1.14.1: a room that we haven't made can't be joined, a wrong signature and a missing permission are refused, and an ended room refuses old tokens.

**No outside servers:** by default LiveKit tells browsers to use Google's STUN servers, which would tell Google the addresses of people in calls. We give the browser an empty list, and LiveKit its
address by the setting above. A TURN server for very strict networks can come later.

## What a call is

- A call belongs to a topic of a channel, or to a direct conversation. Each has one at most. Whoever starts one while another runs joins that.
- **Who may send messages there can start and join.** Who can only read can't: in a call everybody is heard. Archived channels have no calls. Bots can't call.
- Starting one writes an ordinary message, "started a call", with a link. So people are notified as for any message, it's found later, and Zulip's phone app opens the link in the browser. While the call runs, the conversation shows who is in it, and **Join**.
- It ends when the last person has left for a short while, or when the person who started it or an administrator ends it for all.
- Up to 50 people. That's a limit against mistakes, not a promise: nobody has tried that many.

**When someone loses access** (removed from the channel, turned off, signed out everywhere), the server takes them out of the call. It compares each running call with the permissions every 10 seconds, and a new connection is refused at once.
If the topic moves, the call moves with it. If the channel is archived, it ends.

## The page

- A button in the head of a conversation. Before joining, a dialog shows the camera's picture and lets people choose microphone and camera. The camera starts off.
- The call stays open in a bar while people read other conversations. It can be made large. Buttons: microphone, camera, share the screen, leave. All with text, keyboard and screen reader, and who speaks is shown by more than a colour.
- In one window at a time. Joining in another moves the call there.
- LiveKit's browser library (Apache 2.0) is loaded only when someone joins, so the page doesn't get slower for others.
- The browser's rule for camera, microphone and screen opens them for our own page only, and only if calls are set up.

## Zulip's interface

Zulip's operations to make calls at Zoom, Webex and others stay out. Jitsi stays unset, as its default sends people to another company's server. Our operations are under `/whisperwell/1/calls`, and a new event tells of calls that begin, change and end.

## To find out while building

- Whether LiveKit's browser library accepts an address with a path, and what it does when our server refuses a connection.
- What happens behind a proxy that interrupts quiet connections, and when our server restarts during a call. Sound should go on, and the page connect again.
- Whether the container works without extra rights and without writing files, as ours does.

## Checks

- On the server: who may start and join, each way of losing access, tokens of ended calls, two people who start at once, LiveKit being off, and that its other operations stay closed.
- In the browser: two people with made-up cameras and microphones, against a real LiveKit in CI. Keyboard only, right to left, small window.
- **Not possible here:** real microphones, phones, weak networks and many people. The guide will say so until someone has tried.

## Steps

1. Server: settings, tokens, the passed-on connection, calls and their events.
2. The Compose profile, and a check in CI that it starts.
3. The page.
4. Guide, translations, review.

# U2: Sign-in for browsers, apps and bots

Design for [U2](../../paths/u2-sign-in.md), issue #9.

**Status:** written and settled by Claude under the maintainer's standing permission
(2026-12-30). The maintainer hasn't read it yet.

## Intent

Someone can use Zulip's phone app and programs written for Zulip with a Whisperwell
account, whether they have a password or sign in through a provider. When they leave, all
of it ends at once, also when they were only removed at the provider.

## What is there

Browsers sign in with a password or through OpenID Connect providers, and get a session.
Keys are made on the account page, each with a name, and only their hashes are saved.
Deactivating someone ends their sessions and keys. Missing: every way for a program to get
a key, word from the provider that someone left, and links for several people where
passwords are turned off.

## Keys

| Choice | What it means |
|---|---|
| One key for each person, as in Zulip | A lost phone can't be shut out without every other program. The key has to be readable in the database, because the next phone gets the same one |
| **A key for each program** (chosen) | Each sign-in makes a new one, which can end alone. Zulip's programs don't notice |

There are two kinds, in one table:

| | Made by hand, on the account page | By signing in with a program |
|---|---|---|
| Name | What the person types | The program's name from the request, for example "ZulipMobile" |
| Form | `whisperwell_…`, which scanners for leaked secrets can find | 32 letters and digits, because the phone app's one-time pad fits only that |
| Ends by itself | Never. A script may run once a year | After 90 days without use |
| How many | As today | 50. The one that wasn't used for the longest time makes room |

- `POST /fetch_api_key` takes an address and a password, with the limits and answers of
  signing in, and Zulip's error codes. At `/json/` it's the same: the password again.
- `POST /users/me/api_key/regenerate` replaces the key that the request came with, and no
  other. In Zulip there is no other.
- **`POST /whisperwell/1/tokens` needs a proof** that it's still the same person: their
  password, or a sign-in through a provider in the last 10 minutes. Otherwise a session
  that someone got hold of becomes a key that never ends. That closes the gap in
  [decisions.md](../../compat/decisions.md).
- The account page lists both kinds, with the day of the last use, and ends one of them or
  everything except this browser.

## The phone app and providers

The app opens the provider's `login_url` in a browser with `mobile_flow_otp`, 64 random hex
digits. At the end we send the browser to `zulip://login` with the key, encrypted by adding
these digits, and the address, number and site. Only an app on the same phone gets that.

- The app replaces everything after the `?` of `login_url`, so the provider moves into the
  path: `/whisperwell/1/oidc/start/{provider}`. The old form keeps working.
- The digits stay in the browser's cookie for the attempt, like the other secrets, and are
  never saved. The browser gets no session: it's only on its way back to the app.
- Everything else is as for a browser: the same checks, links, invitations and groups.
- Zulip's desktop app shows the server's own pages, and signs in there like a browser. Its
  other way, through the system's browser (`desktop_flow_otp`), is refused with a reason.
  Our own desktop app can bring it.

## How long a phone stays signed in

| Choice | |
|---|---|
| Until someone ends it, as in Zulip | A phone in a drawer can be used years later |
| As long as a browser: 30 days, or 12 hours where the provider's groups give rights | Notifications stop when the key ends, and nobody signs in on a phone twice a day |
| **90 days without use, and 7 days in all where the provider's groups give rights** (chosen) | A phone in use stays signed in. Groups are at most a week old |

Asking the provider again with a refresh token could keep groups fresh without signing in.
It means saving a secret for each phone, so it waits until someone finds a week annoying.

## When someone leaves

| Choice | |
|---|---|
| Only our own Deactivate, as today | Someone who was removed at the provider stays here until an administrator remembers |
| SCIM | The provider manages accounts. A large interface, and more than leaving |
| **Back-channel logout** (chosen) | A small open standard. The provider sends a signed note, and we end what it names. ZeroAuthy can send it |

`POST /whisperwell/1/oidc/logout` for the main provider, and `/logout/{provider}` for the
others. It takes `logout_token` from
[OpenID Connect Back-Channel Logout 1.0](https://openid.net/specs/openid-connect-backchannel-1_0.html),
and checks the signature, issuer, audience, times, the event, and that there is no nonce.

- With `sid` it ends the sessions and program keys from that sign-in. With only `sub`, all
  that came through this provider. So sessions and keys save the issuer, subject and `sid`.
- Only what began before the note was written ends. So the same note can come twice, or
  late, without ending a newer sign-in.
- Keys made by hand stay: they belong to scripts, and a sign-out isn't leaving. An
  administrator who deactivates the account ends them. RUNNING.md says so.
- Resetting a forgotten password or having an administrator remove provider links ends all sessions and API keys, while changing your password with the current one ends only other sessions and leaves the account page button for the rest.
- Live events stop at once, as they do today when a session or key is deleted.
- A wrong note gets 400 and is logged. Many from one network are limited like wrong keys.
- SCIM isn't for 0.1.0.

## Links for several people without passwords

U1 couldn't make them where passwords are turned off, because nobody could show that an
address is theirs. A provider can. `/join` offers the providers, and a verified address
from one of them is enough. The rules for the domain, the role and the number of uses stay.

## Security

- No answer says whether an address has an account, a password, or is turned off, except
  after the right password. Zulip says more only then too.
- Every answer with a key has `Cache-Control: no-store`. Keys, digits and notes are never
  logged.
- Another site can start the trip for the phone app in someone's browser. All it gets is
  their phone opening the app, with a key that only the digits' owner can read, and which
  goes to no site. The app ignores answers that it didn't ask for.
- Tests: two requests at once with the same attempt, a key that ends during a request,
  deactivating while signing in, a note for another audience or provider, one without a
  signature or with the algorithm `none`, an old note, clock differences of a minute.

## Pull requests in order

| | What |
|---|---|
| 1. Keys | Migration, `fetch_api_key`, `regenerate`, ends and limits, the proof for keys made by hand, and the account page |
| 2. Phone app and providers | The path with the provider, the digits, and a test that does what the app does |
| 3. Leaving | Back-channel logout, with the provider of the tests and a check against ZeroAuthy's documentation |
| 4. Links | Links for several people through a provider |

Parity cases: `fetch_api_key` right and wrong, with passwords off, and a new key with the
old one refused. Zulip's Python library in CI gets its key this way.

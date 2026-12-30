# Where Whisperwell differs from Zulip's API

[coverage.md](coverage.md) lists the operations that work. This page says what
answers differently on purpose. Each roadmap item adds its own differences.

| What | Zulip | Whisperwell | Why |
|---|---|---|---|
| An operation that we don't have | Does it | 404 with the code `NOT_SUPPORTED`, which Zulip doesn't have | A 5xx answer would make programs try again and again |
| An address that Zulip doesn't have either | 404, sometimes a page | 404 with the code `BAD_REQUEST`, always JSON | A program can always read the answer |
| `zulip_feature_level` | Promises every feature up to that level | 517, although we leave some out | Programs choose what to send by this number, and Zulip's phone app refuses servers below 277 |
| `whisperwell_version` in the server settings | Doesn't exist | The server's real version | So that a program can tell |
| `realm_name`, `realm_icon`, `realm_description` | The organization's | Always the same, until W4. The icon comes from our server, not from gravatar.com | There is nowhere to set them yet, and another company shouldn't learn who uses the server |
| Making a new API key at `/json/` | A session is enough | `NOT_SUPPORTED`; it needs the current key, at `/api/v1/` | Someone who gets hold of a session must not get a key that outlives it. **Not complete yet:** `POST /whisperwell/1/tokens`, from before this API, still makes a key for a session. U2 replaces it |
| `/json/` without a session | Some operations work for visitors | 401 | We have no public channels for visitors |
| A request from another site to `/json/` | Needs a CSRF token | Refused by what the browser says about its origin, with the code `CSRF_FAILED` | The same protection as the rest of the server, without a token |
| `method` in a form, instead of the real method | Works | Ignored, and named in `ignored_parameters_unsupported` | A second way to say the same, which hides what a request does |
| The size of a request | 25 MB, and files of 100 MB unless it's set otherwise | 1 MB, or 25 MB with files until M8 decides | The limit of the rest of the server |
| Rate limits | For each person | Only for wrong keys so far | Not built yet |
| The key of someone who is deactivated | "Account is deactivated" | "Invalid API key" | Deactivating someone deletes their keys, so the server no longer knows whose it was |
| `WWW-Authenticate` | `realm="zulip"` | `realm="whisperwell"` | Zulip's name isn't our brand |
| A wrong method | JSON that is sent as HTML, or nothing | JSON, sent as JSON | A program can always read the answer |
| A value that the server settings don't know | Says nothing | Named in `ignored_parameters_unsupported` | As for every other operation |

[parity.md](parity.md) shows the comparison with a real Zulip. `test/parity/differences.json` lists each
place where an answer may differ.

B1 decides whether a session may read or replace the API key of a bot.

# Compared with a real Zulip

Written by `go generate ./test/parity`. Don't edit it.

The same requests go to Whisperwell and to the Zulip version in
[upstream.md](../upstream.md), and the answers have to be the same. CI checks both. A case
says what it shows and which of Zulip's own tests it was made from. There is no
percentage: many of those tests check several things at once, or only Zulip's
inside.

- **Same:** every answer is like Zulip's, apart from the differences below that are everywhere.
- **Differs on purpose:** [decisions.md](decisions.md) gives the reasons.
- **Not yet:** it needs an operation that isn't built. Whatever comes before that is compared.

Everywhere:

- `headers.WWW-Authenticate`: Zulip has `"Basic realm=\"zulip\""`, we have `"Basic realm=\"whisperwell\""`. Zulip's name isn't our brand.
- `headers.WWW-Authenticate`: Zulip has `"Session realm=\"zulip\""`, we have `"Session realm=\"whisperwell\""`. Zulip's name isn't our brand.
- `body`: Zulip has `"a page"`, we have `{"code":"BAD_REQUEST","msg":"There is nothing at this address.","result":"error"}`. A program can always read the answer.
- `headers.Content-Type`: Zulip has `"not JSON, although the body is"`, we have `"(missing)"`. JSON is sent as JSON.

## Access

| Case | State | From |
|---|---|---|
| What the server says about itself, with and without a key | differs on purpose in 4 places | `test_auth_backends.py: FetchAuthBackends` |
| Requests without a key, and with one that doesn't work | differs on purpose in 1 place | `test_decorators.py: ValidateApiKeyTest`, `test_decorators.py: TestValidateApiKey`, `test_decorators.py: RestAPITest` |
| A session doesn't work for programs, and a key doesn't work for pages | same | `test_decorators.py: RestAPITest` |
| Addresses and methods that don't exist | same | `test_decorators.py: RestAPITest` |
| Values that are missing or have the wrong type | not yet: `send-message` | `test_message_send.py: MessagePOSTTest` |

Not asked:

- Rate limits. Ours only count wrong keys so far, and the real Zulip in the tests has none.
- Incoming webhooks and their keys. B1 adds them.

## Events

| Case | State | From |
|---|---|---|
| A direct message arrives at the two people it's between, and at nobody else, the owner included | not yet: `register-queue` | `test_event_queue.py: EventQueueTest` |

Not asked:

- Everything but one direct message. M4 adds the rest. This case shows that the tool can save events.

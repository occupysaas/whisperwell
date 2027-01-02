# Answer messages from your own server

A bot can pass questions on to a program of yours. Someone mentions the bot, or types
`/deploy staging`. Your program gets a web request, and what it answers becomes the bot's
message. Programs written for Zulip's outgoing webhooks work with a new address and token.

## Make the bot

In **Your account > Bots**, choose **Create bot** and the kind **For answers from another
server**. It needs the right to create all kinds of bots.

- **Service address** is where the requests go. It has to begin with `https://` and be on the
  internet. For a program in your own network, whoever runs the server lists its site in
  `WHISPERWELL_WEBHOOK_SITES`, such as `http://10.0.0.5:8080`.
- **Command** is optional. With `deploy`, the bot also gets channel messages that begin with
  `/deploy`. Everyone in the channel sees such a message, like any other.

Keep the token and the signing secret that you see then. They are shown once. **Create new key**
replaces both, and the bot's key.

## What your program gets

A `POST` with JSON, for each message of a person

- in a direct conversation with the bot: `"trigger": "direct_message"`
- in a channel, that mentions the bot by name: `"trigger": "mention"`
- in a channel, that begins with its command: `"trigger": "command"`

```json
{
  "trigger": "command",
  "data": "/deploy staging",
  "token": "the token",
  "bot_email": "deploy-bot@whisperwell.invalid",
  "bot_full_name": "Deploy",
  "message": {
    "id": 42,
    "type": "stream",
    "display_recipient": "Releases",
    "subject": "Today",
    "sender_full_name": "Ada Bello",
    "content": "/deploy staging",
    "rendered_content": "<p>/deploy staging</p>"
  }
}
```

`message` has more than this: all that Zulip's API says about a message. Messages of other bots,
edits, and mentions of a group or of everyone don't call a bot. Nor does a private channel that
neither the bot nor its owner is in.

With the format **Slack**, the request is a form with the fields of Slack's older outgoing
webhooks, such as `text`, `user_name` and `channel_name`.

## What it answers

```json
{"content": "Staging is **up to date**."}
```

The answer goes to the same topic or conversation, and can have the same formatting as any
message. In Slack's format it's `{"text": "…"}`. To say nothing, send an empty answer with the status 200.

Answer within 10 seconds. For work that takes longer, answer at once, and send the result later
through the API with the bot's key.

Without a connection or an answer in time, and for the status 429, 502, 503 or 504, the same
request comes again after 5 seconds, 30 seconds and 2 minutes. Then the bot says that it
couldn't get an answer, and its owner gets a message with the reason.

## Check that a request is real

Compare `token`, or check the signature. The signature also shows that nobody changed the
request, and the secret is never sent. It follows
[Standard Webhooks](https://www.standardwebhooks.com), which has libraries for many languages.

A complete program in Python, without any library:

```python
import base64, hashlib, hmac, json, os, time
from http.server import BaseHTTPRequestHandler, HTTPServer

SECRET = base64.b64decode(os.environ["SIGNING_SECRET"].removeprefix("whsec_"))


def is_real(headers, body):
    sent = headers.get("webhook-timestamp", "0")
    if not sent.isdigit() or abs(time.time() - int(sent)) > 300:
        return False
    signed = f"{headers.get('webhook-id', '')}.{sent}.".encode() + body
    right = "v1," + base64.b64encode(hmac.digest(SECRET, signed, hashlib.sha256)).decode()
    return hmac.compare_digest(right, headers.get("webhook-signature", ""))


class Service(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("content-length", 0)))
        if not is_real(self.headers, body):
            self.send_error(403)
            return
        question = json.loads(body)
        name = question["message"]["sender_full_name"]
        answer = json.dumps({"content": f"Hello {name}, you wrote: {question['data']}"}).encode()
        self.send_response(200)
        self.send_header("content-length", str(len(answer)))
        self.end_headers()
        self.wfile.write(answer)


HTTPServer(("127.0.0.1", 8090), Service).serve_forever()
```

`webhook-id` is the same each time a request comes again. If your program changes something,
remember the ones it has done.

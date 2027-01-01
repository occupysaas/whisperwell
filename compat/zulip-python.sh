#!/usr/bin/env bash
# Asks a running Whisperwell with Zulip's Python library, unchanged. CI runs it
# with a database that nobody uses. Needs go, curl and python3 with venv. The library is only
# installed here: nobody reads or adapts its code (see PORTING.md).
#
# Settings, from the environment:
#   WHISPERWELL_DATABASE_URL
set -euo pipefail
cd "$(dirname "$0")/.."
: "${WHISPERWELL_DATABASE_URL:?}"

address=127.0.0.1:18592
work=$(mktemp -d)
server=
finish() {
	status=$?
	[ -z "$server" ] || kill "$server" || true
	[ "$status" = 0 ] || cat "$work/whisperwell.log" || true
	rm -rf "$work"
	exit "$status"
}
trap finish EXIT

password="correct horse battery $RANDOM"
python3 -m venv "$work/venv"
"$work/venv/bin/pip" install --quiet --disable-pip-version-check zulip==0.9.1
go build -o "$work/whisperwell" ./cmd/whisperwell
WHISPERWELL_ADDR=$address "$work/whisperwell" >"$work/whisperwell.log" 2>&1 &
server=$!
curl -fsS --retry 30 --retry-delay 1 --retry-connrefused "http://$address/healthz"
echo

# An account with a key, as a person gets them.
printf '%s\n' "$password" | "$work/whisperwell" add-user -email live@example.com -name "Live Test"
export password

"$work/venv/bin/python" - "http://$address" <<'PYTHON'
import os
import sys
import threading

import zulip

client = zulip.Client(email="mei@example.com", api_key="whisperwell_WRONGKEYWRONGKEYWRONGKEYWRONGKEYWRONGKEYWRONGKEYWXYZ", site=sys.argv[1], retry_on_errors=False)
settings = client.call_endpoint(url="server_settings", method="GET")
assert settings["result"] == "success", settings
assert (settings["zulip_version"], settings["zulip_feature_level"]) == ("13.5", 517), settings
refused = client.call_endpoint(url="users/me", method="GET")
assert (refused["result"], refused["code"]) == ("error", "UNAUTHORIZED"), refused
missing = client.call_endpoint(url="saved_snippets", method="GET")
assert (missing["result"], missing["code"]) == ("error", "NOT_SUPPORTED"), missing

# One program waits for messages, and another sends one.
signed_in = client.call_endpoint(url="fetch_api_key", method="POST", request={"username": "live@example.com", "password": os.environ.pop("password")})
assert signed_in["result"] == "success"
live = zulip.Client(email=signed_in["email"], api_key=signed_in["api_key"], site=sys.argv[1])
queue = live.register(event_types=["message"])
assert queue["result"] == "success", queue
got = []


def wait():
    last = queue["last_event_id"]
    while not got:
        answer = live.get_events(queue_id=queue["queue_id"], last_event_id=last)
        assert answer["result"] == "success", answer
        for event in answer["events"]:
            last = event["id"]
            if event["type"] == "message":
                got.append(event["message"]["content"])


waiting = threading.Thread(target=wait, daemon=True)
waiting.start()
sent = live.send_message({"type": "private", "to": [live.get_profile()["user_id"]], "content": "Hello **you**"})
assert sent["result"] == "success", sent
waiting.join(timeout=20)
assert got == ["Hello **you**"], got
print("Zulip's Python library works with", settings["realm_name"], settings["whisperwell_version"])
PYTHON

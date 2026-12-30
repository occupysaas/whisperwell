#!/usr/bin/env bash
# Asks a running Whisperwell with Zulip's Python library, unchanged. CI runs it
# with an empty database. Needs go, curl and python3 with venv. The library is only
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

python3 -m venv "$work/venv"
"$work/venv/bin/pip" install --quiet --disable-pip-version-check zulip==0.9.1
go build -o "$work/whisperwell" ./cmd/whisperwell
WHISPERWELL_ADDR=$address "$work/whisperwell" >"$work/whisperwell.log" 2>&1 &
server=$!
curl -fsS --retry 30 --retry-delay 1 --retry-connrefused "http://$address/healthz"
echo

"$work/venv/bin/python" - "http://$address" <<'PYTHON'
import sys

import zulip

client = zulip.Client(email="mei@example.com", api_key="whisperwell_WRONGKEYWRONGKEYWRONGKEYWRONGKEYWRONGKEYWRONGKEYWXYZ", site=sys.argv[1], retry_on_errors=False)
settings = client.call_endpoint(url="server_settings", method="GET")
assert settings["result"] == "success", settings
assert (settings["zulip_version"], settings["zulip_feature_level"]) == ("13.5", 517), settings
refused = client.call_endpoint(url="users/me", method="GET")
assert (refused["result"], refused["code"]) == ("error", "UNAUTHORIZED"), refused
missing = client.call_endpoint(url="drafts", method="GET")
assert (missing["result"], missing["code"]) == ("error", "NOT_SUPPORTED"), missing
print("Zulip's Python library works with", settings["realm_name"], settings["whisperwell_version"])
PYTHON

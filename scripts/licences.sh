#!/usr/bin/env bash
# Usage: scripts/licences.sh
# Fails if something built into Whisperwell has a licence that isn't allowed.
set -euo pipefail
cd "$(dirname "$0")/.."

# chroma is MIT, but its COPYING also has the licence of a font, which the tool can't
# read. The font is only in chroma's formatters, and we don't build those in. Read
# COPYING again when it changes.
chroma=github.com/alecthomas/chroma/v2
read_before=13654b052f885cb3fa47d7343e13975d9c8a64c3bcd84993c35d5eb01f22b23f
if [ "$(sha256sum <"$(go list -m -f '{{.Dir}}' $chroma)/COPYING")" != "$read_before  -" ]; then
	echo "The licence of $chroma changed. Read it, then update this script." >&2
	exit 1
fi
built=$(go list -deps ./cmd/whisperwell)
if grep -q "^$chroma/formatters" <<<"$built"; then
	echo "$chroma/formatters has a font under the OFL, which isn't allowed." >&2
	exit 1
fi

go run github.com/google/go-licenses/v2@v2.0.1 check ./cmd/whisperwell \
	--allowed_licenses=Apache-2.0,BSD-2-Clause,BSD-3-Clause,ISC,MIT --ignore $chroma

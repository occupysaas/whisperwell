#!/usr/bin/env bash
# Usage: scripts/notices.sh <folder>
# Writes what must go with every copy of Whisperwell: its licence and notice, and the
# licence texts of everything built into it. Build the web app first: it lists
# its own packages. CI checks which licences are allowed; this fails if a text
# is missing. GOOS and GOARCH choose the platform.
set -euo pipefail

mkdir -p "$1"
to=$(cd "$1" && pwd)
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The tool itself runs here, whatever the platform. Same version as in licences.sh,
# which also says why chroma and a part of goja are left out here. Their texts are added below.
GOOS='' GOARCH='' GOBIN=$work go install github.com/google/go-licenses/v2@v2.0.1
"$work/go-licenses" save ./cmd/whisperwell --save_path "$work/go" --ignore github.com/occupysaas/whisperwell --ignore github.com/alecthomas/chroma/v2 --ignore github.com/dop251/goja/ftoa 2>"$work/log" ||
	{ cat "$work/log" >&2; exit 1; }

# Linux distributions may keep Go's own licence elsewhere.
go_license=$(go env GOROOT)/LICENSE
[ -f "$go_license" ] || go_license=/usr/share/licenses/go/LICENSE

section() {
	local line
	line=$(printf '=%.0s' {1..80})
	printf '%s\n%s\n%s\n\n' "$line" "$1" "$line"
	cat "$2"
	echo
}

cp LICENSE NOTICE "$to/"
{
	section "The Go standard library" "$go_license"
	(cd "$work/go" && find . -type f | LC_ALL=C sort) >"$work/files"
	while IFS= read -r file; do
		section "${file#./}" "$work/go/$file"
	done <"$work/files"
	section "github.com/alecthomas/chroma/v2/COPYING" "$(go list -m -f '{{.Dir}}' github.com/alecthomas/chroma/v2)/COPYING"
	goja=$(go list -m -f '{{.Dir}}' github.com/dop251/goja)/ftoa
	section "github.com/dop251/goja/ftoa/LICENSE_LUCENE" "$goja/LICENSE_LUCENE"
	section "github.com/dop251/goja/ftoa/internal/fast/LICENSE_V8" "$goja/internal/fast/LICENSE_V8"
	section "KaTeX" internal/markup/katex/LICENSE
	cat web/dist/licenses.txt
} >"$to/THIRD-PARTY-LICENSES.txt"

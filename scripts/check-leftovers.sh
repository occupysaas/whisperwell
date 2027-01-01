#!/usr/bin/env bash
# Usage: scripts/check-leftovers.sh
# Fails if words of the project that the skeleton came from are left in code,
# texts or settings. docs/siblings.md says what came from there.
set -euo pipefail
cd "$(dirname "$0")/.."

# A line may say that something came from there. Printing functions of Go are
# called Sprint too. Zulip's own texts for the formatter have an address with one.
# These read what such a tool sends, so they name it.
integrations=(':!internal/webhooks/jira*.go' ':!internal/webhooks/document.go' ':!internal/webhooks/webhooks.go' ':!internal/server/suite_test.go'
	':!test/parity/cases_webhooks.go' ':!test/parity/answers/webhooks/jira.json' ':!web/src/bots/bots.ts')
if git grep -niIE 'gidora|jira|(^|[^.])sprint' -- . ':!NOTICE' ':!docs/' ':!*package-lock.json' ':!PORTING.md' ':!api/upstream/' ':!internal/markup/fixture_test.go' \
	':!scripts/check-leftovers.sh' "${integrations[@]}" |
	grep -vE "(from|in) Gidora"; then
	echo "Remove these words. A note on the origin says \"from Gidora\"." >&2
	exit 1
fi
echo "No leftovers."

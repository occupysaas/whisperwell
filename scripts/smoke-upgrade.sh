#!/usr/bin/env bash
# Usage: scripts/smoke-upgrade.sh <old version> [new version]
# Starts a release from what was published, fills it, and upgrades it as README.md describes.
# What people see has to be the same before and after. Deletes all of it at the end. The new
# version's image has to be here already. Without one it builds the image.
set -euo pipefail
cd "$(dirname "$0")/.."
# What is exported here wins over .env and could name a real installation.
for name in $(compgen -e); do
	case $name in COMPOSE_* | WHISPERWELL_*) unset "$name" ;; esac
done
old=$1 new=${2:-smoke-upgrade}
work=$(mktemp -d)
site=http://127.0.0.1:18593
[ $# != 1 ] || docker build -q --build-arg VERSION="$new" -t "ghcr.io/occupysaas/whisperwell:$new" .
curl -sSL --fail --retry 5 -o "$work/compose.yaml" "https://github.com/occupysaas/whisperwell/releases/download/v$old/compose.yaml"
compose() { (cd "$work" && docker compose -p whisperwell-smoke-upgrade "$@"); }
version() { printf 'WHISPERWELL_PORT=18593\nWHISPERWELL_VERSION=%s\n' "$1" >"$work/.env"; }
version "$old"
finish() {
	status=$?
	[ "$status" = 0 ] || compose logs --tail 50 || true
	compose down --volumes || status=1
	[ "$new" != smoke-upgrade ] || docker image rm "ghcr.io/occupysaas/whisperwell:$new" || status=1
	rm -rf "$work"
	exit "$status"
}
trap finish EXIT
ready() { curl -sS --fail -o /dev/null --retry 60 --retry-delay 2 --retry-all-errors "$site/healthz"; }

password=$(openssl rand -hex 16)
sign_in() {
	printf '{"email":"%s@example.com","password":"%s"}' "$1" "$password" |
		curl -sS --fail -o /dev/null -c "$work/$1" -H 'Content-Type: application/json' --data @- "$site/whisperwell/1/session"
}
as() {
	local who=$1 path=$2
	shift 2
	curl -sS --fail -b "$work/$who" "$@" "$site$path"
}
# see <person> prints what they see, without what a newer version may add or write differently.
see() {
	as "$1" '/json/messages?anchor=newest&num_before=1000&num_after=0&narrow=%5B%5D&apply_markdown=false' |
		jq -S '.messages[] | {id, sender_id, type, stream_id, subject, content, timestamp, flags: (.flags | sort),
			to: (if .type == "private" then [.display_recipient[].id] | sort else null end),
			reactions: [.reactions[] | [.user_id, .emoji_name]] | sort}'
	as "$1" /json/register --data-urlencode 'fetch_event_types=["message","update_message_flags","subscription","realm_user","realm_user_groups","user_topic"]' \
		--data-urlencode 'event_types=[]' |
		jq -S '{unread: [.unread_msgs | .streams, .pms, .huddles | .[].unread_message_ids[]] | sort,
			channels: [.subscriptions, .unsubscribed, .never_subscribed | map([.stream_id, .name, .invite_only, .color])],
			people: [.realm_users[] | [.user_id, .full_name, .role]] | sort, topics: [.user_topics[] | [.stream_id, .topic_name, .visibility_policy]] | sort,
			groups: [.realm_user_groups[] | [.id, .name, (.members | sort)]] | sort}'
}

echo "Fill $old"
compose up -d
ready
compose stop whisperwell
printf '%s\n' "$password" | compose run --rm -T whisperwell demo
compose up -d
ready
sign_in ada
sign_in mei
printf 'what was agreed' >"$work/notes.txt"
file=$(as ada /json/user_uploads -F "file=@$work/notes.txt" | jq -r .url)
as mei /json/users/me/subscriptions | jq -e '.subscriptions | length > 0' >/dev/null
channel=$(as ada /json/users/me/subscriptions | jq -r '.subscriptions[0].stream_id')
as ada /json/messages --data-urlencode type=stream --data-urlencode "to=$channel" --data-urlencode topic=upgrade \
	--data-urlencode "content=**Notes**: [notes]($file)" >/dev/null
for who in ada mei; do see "$who" >"$work/$who.before"; done
[ "$(jq -s '[.[] | select(.id)] | length' "$work/ada.before")" -gt 10 ]
grep -q '"upgrade"' "$work/ada.before"

echo "Copy the database, and upgrade to $new"
compose stop whisperwell
compose exec -T db pg_dump -U whisperwell -Fc whisperwell >"$work/whisperwell.dump"
compose exec -T db pg_restore --list <"$work/whisperwell.dump" >/dev/null
cp compose.yaml "$work/compose.yaml"
version "$new"
compose up -d
ready
compose exec -T whisperwell /whisperwell version | grep -qxF "$new"

echo "Everything is as it was"
for who in ada mei; do
	as "$who" /json/users/me >/dev/null # still signed in
	sign_in "$who"
	see "$who" | diff "$work/$who.before" -
done
[ "$(as ada "$file")" = 'what was agreed' ]
as mei /json/messages --data-urlencode type=stream --data-urlencode "to=$channel" --data-urlencode topic=upgrade \
	--data-urlencode content=works | jq -e .id >/dev/null

echo "The old version refuses the new database"
compose stop whisperwell
version "$old"
if compose run --rm -T whisperwell demo </dev/null 2>"$work/refused"; then
	echo "It went on"
	exit 1
fi
grep -i 'newer\|version' "$work/refused"
echo "All good"

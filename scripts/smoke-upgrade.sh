#!/usr/bin/env bash
# Usage: scripts/smoke-upgrade.sh <old version> [new version]
# Starts a release from what was published, fills it, and upgrades it as README.md describes.
# What people see has to be the same before and after, and again after going back with the
# copy. Deletes all of it at the end. The new version's image has to be here already. Without
# one it builds the image.
set -euo pipefail
cd "$(dirname "$0")/.."
# What is exported here wins over .env and could name a real installation.
for name in $(compgen -e); do
	case $name in COMPOSE_* | WHISPERWELL_*) unset "$name" ;; esac
done
old=$1 new=${2:-smoke-upgrade}
work=$(mktemp -d)
site=http://127.0.0.1:18593
# A name of its own, so that it never meets another installation.
project=whisperwell-upgrade-$(openssl rand -hex 4)
compose() { (cd "$work" && docker compose -p "$project" "$@"); }
version() { printf 'WHISPERWELL_PORT=18593\nWHISPERWELL_VERSION=%s\n' "$1" >"$work/.env"; }
built=
finish() {
	status=$?
	if [ -s "$work/compose.yaml" ]; then
		[ "$status" = 0 ] || compose logs --tail 50 || true
		compose down --volumes || status=1
	fi
	[ -z "$built" ] || docker image rm "ghcr.io/occupysaas/whisperwell:$new" || status=1
	rm -rf "$work"
	exit "$status"
}
trap finish EXIT
if [ $# = 1 ]; then
	docker build -q --build-arg VERSION="$new" -t "ghcr.io/occupysaas/whisperwell:$new" .
	built=yes
fi
curl -sSL --fail --retry 5 -o "$work/compose.yaml" "https://github.com/occupysaas/whisperwell/releases/download/v$old/compose.yaml"
cp "$work/compose.yaml" "$work/old.yaml"
version "$old"
is() { [ "$(compose exec -T whisperwell /whisperwell version)" = "$1" ]; }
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
me() { as "$1" /json/users/me | jq -e .user_id; }
# see <person> <file> writes what they see, without what a newer version may add or write differently.
see() {
	as "$1" '/json/messages?anchor=newest&num_before=1000&num_after=0&narrow=%5B%5D&apply_markdown=false' >"$work/messages"
	as "$1" /json/register --data-urlencode 'fetch_event_types=["message","update_message_flags","subscription","realm_user","realm_user_groups","user_topic"]' \
		--data-urlencode 'event_types=[]' >"$work/state"
	jq -eS '.messages[] | {id, sender_id, type, stream_id, subject, content, timestamp, flags: (.flags | sort),
		to: (if .type == "private" then [.display_recipient[].id] | sort else null end),
		reactions: [.reactions[] | [.user_id, .emoji_name]] | sort}' "$work/messages" >"$2"
	jq -eS '{unread: [.unread_msgs | .streams, .pms, .huddles | .[].unread_message_ids[]] | sort,
		channels: [.subscriptions, .unsubscribed, .never_subscribed | map([.stream_id, .name, .invite_only, .color])],
		people: [.realm_users[] | [.user_id, .full_name, .role]] | sort, topics: [.user_topics[] | [.stream_id, .topic_name, .visibility_policy]] | sort,
		groups: [.realm_user_groups[] | [.id, .name, (.members | sort)]] | sort}' "$work/state" >>"$2"
	# An empty answer would be the same before and after.
	jq -es 'length > 10 and (.[-1] | (.people | length > 5) and (.channels[0] | length > 0) and (.groups | length > 0))' "$2" >/dev/null
}
# same compares what both see, and the file, with what they saw in the beginning.
same() {
	for who in ada mei; do
		see "$who" "$work/now"
		diff "$work/$who.before" "$work/now"
	done
	as ada "$file" >"$work/now"
	diff "$work/notes.txt" "$work/now"
}

echo "Fill $old"
compose up -d
ready
is "$old"
compose stop whisperwell
printf '%s\n' "$password" | compose run --rm -T whisperwell demo
compose up -d
ready
sign_in ada
sign_in mei
printf 'what was agreed' >"$work/notes.txt"
file=$(as ada /json/user_uploads -F "file=@$work/notes.txt" | jq -er .url)
channel=$(as ada /json/users/me/subscriptions | jq -er '.subscriptions[0].stream_id')
as ada /json/messages --data-urlencode type=stream --data-urlencode "to=$channel" --data-urlencode topic=upgrade \
	--data-urlencode "content=**Notes**: [notes]($file)" | jq -e .id >/dev/null
for who in ada mei; do
	see "$who" "$work/$who.before"
	me "$who" >"$work/$who.id"
done
grep -q '"upgrade"' "$work/ada.before"

echo "Copy the database, and upgrade to $new"
compose stop whisperwell
compose exec -T db pg_dump -U whisperwell -Fc whisperwell >"$work/whisperwell.dump"
compose exec -T db pg_restore --list <"$work/whisperwell.dump" >/dev/null
cp compose.yaml "$work/compose.yaml"
version "$new"
compose up -d
ready
is "$new"

echo "Everything is as it was"
for who in ada mei; do
	[ "$(me "$who")" = "$(cat "$work/$who.id")" ] # still signed in
	sign_in "$who"
done
same
as mei /json/messages --data-urlencode type=stream --data-urlencode "to=$channel" --data-urlencode topic=upgrade \
	--data-urlencode content=works | jq -e .id >/dev/null

echo "The old version refuses the new database"
compose stop whisperwell
version "$old"
if printf '%s\n' "$password" | compose run --rm -T whisperwell demo 2>"$work/refused"; then
	echo "It went on"
	exit 1
fi
grep 'the database was used by a newer Whisperwell' "$work/refused"

echo "Go back with the copy"
compose down --volumes
cp "$work/old.yaml" "$work/compose.yaml"
compose up -d --wait db
compose exec -T db pg_restore -U whisperwell -d whisperwell --exit-on-error <"$work/whisperwell.dump"
compose up -d
ready
is "$old"
sign_in ada
sign_in mei
same
echo "All good"

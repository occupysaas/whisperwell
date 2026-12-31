#!/usr/bin/env bash
# Starts or stops the real Zulip that Whisperwell is compared with. It is only for
# tests: it has made-up people, known passwords and no way to the internet.
#
#   test/parity/zulip.sh start     start it and wait until it answers (4 GB of memory)
#   test/parity/zulip.sh stop      stop it and delete everything in it
#   test/parity/zulip.sh realms N  create N organizations and print them as JSON
#
# Settings, from the environment:
#   CONTAINERS  docker (the default) or podman
#   PORT        where it listens on this computer (18443)
#
# The settings of the services follow compose.yaml of zulip/docker-zulip, tag
# 13.5-0, commit 484a4e1921a3848fbc9eab01449057eb604e460b (Apache-2.0).
set -euo pipefail
cd "$(dirname "$0")"

run=${CONTAINERS:-docker}
name=whisperwell-parity
port=${PORT:-18443}
password=only-for-tests

zulip=ghcr.io/zulip/zulip-server:13.5-0@sha256:1c928100b3e7744ab34da01418dbf8529a2403188ad4d7e1c5bc20792cf95fa6
database=docker.io/zulip/zulip-postgresql:14@sha256:e71ba8616fa42cdc1b248f51263d9290c29681cb8c1992eb9b498af0bb656b29
memcached=docker.io/library/memcached:alpine@sha256:6cddaa7796e9322de7ca2778b48ed7878c51b6514acaa68773f3282a75c76f32
rabbitmq=docker.io/library/rabbitmq:4.2@sha256:0b7d3c89232873db9efac8827086e3a886be3a44e5fd44ad6576988458e1925f
redis=docker.io/library/redis:alpine@sha256:7c001f908c1ff6b7cb87fabf75dce17abea4de0f4a4a1e26d94a43a7c2a4ddb2

stop() {
	for part in zulip redis rabbitmq memcached database; do
		"$run" rm --force --volumes "$name-$part" >/dev/null 2>&1 || true
	done
	"$run" network rm "$name" >/dev/null 2>&1 || true
}

# All of them share one network, so that each finds the others at 127.0.0.1.
service() {
	local part=$1
	shift
	"$run" run --detach --name "$name-$part" --network "container:$name-database" "$@" >/dev/null
}

start() {
	stop
	for image in "$zulip" "$database" "$memcached" "$rabbitmq" "$redis"; do
		"$run" pull --quiet "$image" >/dev/null &
	done
	wait
	"$run" network create "$name" >/dev/null
	"$run" run --detach --name "$name-database" --network "$name" --dns 127.0.0.1 --publish "127.0.0.1:$port:443" --memory 512m \
		--env POSTGRES_DB=zulip --env POSTGRES_USER=zulip --env "POSTGRES_PASSWORD=$password" "$database" >/dev/null
	# Nothing answers at that DNS address. Without this route only this computer can be reached, and not the internet. An
	# internal network can't be used, because it publishes no port.
	"$run" run --rm --network "container:$name-database" --cap-add NET_ADMIN --user root --entrypoint ip "$redis" route del default
	if "$run" run --rm --network "container:$name-database" --entrypoint ping "$redis" -c 1 -W 2 1.1.1.1 >/dev/null 2>&1 ||
		"$run" run --rm --network "container:$name-database" --entrypoint getent "$redis" hosts zulip.com >/dev/null 2>&1; then
		echo "The test server can reach the internet." >&2
		exit 1
	fi
	service memcached --memory 128m "$memcached" sh -euc "
		export SASL_CONF_PATH=/home/memcache/memcached.conf MEMCACHED_SASL_PWDB=/home/memcache/memcached-sasl-db
		echo 'mech_list: plain' >\$SASL_CONF_PATH
		echo zulip@\$HOSTNAME:$password >\$MEMCACHED_SASL_PWDB
		echo zulip@localhost:$password >>\$MEMCACHED_SASL_PWDB
		exec memcached -S"
	service rabbitmq --memory 512m --env RABBITMQ_DEFAULT_USER=zulip --env "RABBITMQ_DEFAULT_PASS=$password" "$rabbitmq"
	service redis --memory 128m "$redis" redis-server --requirepass "$password"
	service zulip --memory 3g \
		--env SETTING_EXTERNAL_HOST=parity.test --env SETTING_ZULIP_ADMINISTRATOR=admin@parity.test \
		--env CERTIFICATES=self-signed --env AUTO_BACKUP_ENABLED=False \
		--env CONFIG_application_server__queue_workers_multiprocess=false \
		--env SETTING_RATE_LIMITING=False --env SETTING_RATE_LIMITING_AUTHENTICATE=False --env SETTING_SEND_LOGIN_EMAILS=False \
		--env "SECRETS_postgres_password=$password" --env "SECRETS_memcached_password=$password" \
		--env "SECRETS_rabbitmq_password=$password" --env "SECRETS_redis_password=$password" "$zulip"
	for try in {1..150}; do
		# It answers this address only from inside.
		if "$run" exec "$name-zulip" curl --insecure --silent --fail --output /dev/null --max-time 5 https://localhost/health; then
			echo "Zulip answers at 127.0.0.1:$port." >&2
			return
		fi
		if [ "$("$run" inspect --format '{{.State.Running}}' "$name-zulip")" != true ] || [ "$try" = 150 ]; then
			"$run" logs --tail 60 "$name-zulip" >&2
			exit 1
		fi
		sleep 2
	done
}

case "${1:-}" in
start) start ;;
stop) stop ;;
realms)
	# The last line of the output, because Zulip's code may write others first.
	{ echo "COUNT = $2" && cat realms.py; } |
		"$run" exec --interactive "$name-zulip" su zulip -c "/home/zulip/deployments/current/manage.py shell --verbosity 0" | tail -n 1
	;;
*)
	sed -n '2,13s/^# \{0,1\}//p' zulip.sh
	exit 2
	;;
esac

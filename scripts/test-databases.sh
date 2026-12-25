#!/usr/bin/env bash
# Runs the tests of the examples on every supported server database. Each one
# runs in a container that is removed at the end; the data lives in memory.
# Extra arguments go to go test: scripts/test-databases.sh -run TestUpsert
set -euo pipefail
cd "$(dirname "$0")/.."

containers=()
cleanup() {
	if [ "${#containers[@]}" -gt 0 ]; then
		docker stop "${containers[@]}" >/dev/null
	fi
}
trap cleanup EXIT

failed=0
for image in mysql:8.4 mysql:8.0 mariadb:11.4; do
	container="$(docker run -d --rm --tmpfs /var/lib/mysql \
		-e MYSQL_ROOT_PASSWORD=protent -p 127.0.0.1::3306 "$image")"
	containers+=("$container")
	client="${image%%:*}"

	# The image starts a temporary server first. That one does not listen on
	# TCP, so ask over TCP.
	ready=0
	for _ in $(seq 60); do
		if docker exec "$container" "$client" -h127.0.0.1 -uroot -pprotent -e 'SELECT 1' >/dev/null 2>&1; then
			ready=1
			break
		fi
		sleep 1
	done
	if [ "$ready" -eq 0 ]; then
		echo "$image did not start" >&2
		docker logs --tail 20 "$container" >&2
		exit 1
	fi

	address="$(docker port "$container" 3306/tcp)"
	echo "== $image"
	for dir in internal/example examples/shop; do
		GOWORK=off PROTENT_TEST_MYSQL="root:protent@tcp($address)/" \
			go -C "$dir" test -count=1 "$@" ./... | grep -v 'no test files' || failed=1
	done
done
exit "$failed"

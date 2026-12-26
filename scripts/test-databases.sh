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

# start runs a container of $image, with the given options of docker run, and sets
# address to its port. The command $ready tells whether it accepts connections.
start() {
	local port="$1"
	shift
	container="$(docker run -d --rm -p "127.0.0.1::$port" "$@" "$image")"
	containers+=("$container")
	for _ in $(seq 60); do
		if docker exec "$container" "${ready[@]}" >/dev/null 2>&1; then
			address="$(docker port "$container" "$port/tcp")"
			return
		fi
		sleep 1
	done
	echo "$image did not start" >&2
	docker logs --tail 20 "$container" >&2
	exit 1
}

failed=0
for image in mysql:8.4 mysql:8.0 mariadb:11.4 postgres:17; do
	# The images start a temporary server first. That one does not listen on TCP, so
	# ask over TCP.
	case "$image" in
	postgres:*)
		ready=(pg_isready -h127.0.0.1 -Upostgres)
		start 5432 --tmpfs /var/lib/postgresql/data -e POSTGRES_PASSWORD=protent
		variable="PROTENT_TEST_POSTGRES=postgres://postgres:protent@$address/"
		;;
	*)
		ready=("${image%%:*}" -h127.0.0.1 -uroot -pprotent -e 'SELECT 1')
		start 3306 --tmpfs /var/lib/mysql -e MYSQL_ROOT_PASSWORD=protent
		variable="PROTENT_TEST_MYSQL=root:protent@tcp($address)/"
		;;
	esac

	echo "== $image"
	for dir in internal/integration examples/shop; do
		env GOWORK=off "$variable" \
			go -C "$dir" test -count=1 "$@" ./... | grep -v 'no test files' || failed=1
	done
done
exit "$failed"

#!/bin/sh
# Bounded, disposable Docker fixture. No host ports or provider credentials.
set -eu
repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/aggro-native-projection.XXXXXX")
cache=${NATIVE_TEST_CACHE:-${TMPDIR:-/tmp}/aggro-native-test-cache}
go_image=${NATIVE_TEST_GO_IMAGE:-golang:1.27.3-bookworm}
pg_image=${NATIVE_TEST_PG_IMAGE:-postgres:18-bookworm}
tag=$(basename "$work" | tr '[:upper:].' '[:lower:]-')
pg="$tag-pg"
build="$tag-build"
test="$tag-test"
cleanup() {
  result=$?
  trap - EXIT
  removed=true
  for name in "$test" "$build" "$pg"; do
    # Never-created/already-removed containers are harmless. A failed deletion
    # or unavailable daemon is not proof of absence and cannot report success.
    docker rm -f "$name" >/dev/null 2>&1 || true
    if remaining=$(docker ps -a --filter "name=^/${name}$" --format '{{.Names}}' 2>/dev/null); then
      if [ -n "$remaining" ]; then removed=false; fi
    else
      removed=false
    fi
  done
  if [ "$removed" = true ]; then
    rm -rf "$work"
  else
    echo "Fixture container cleanup unresolved; retained $work" >&2
    if [ "$result" = 0 ]; then result=1; fi
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP
mkdir -p "$cache/modules" "$cache/build"
docker image inspect "$go_image" >/dev/null
docker image inspect "$pg_image" >/dev/null
# Build the real bridge and test peer in their isolated module. The backend test
# is a separate executable; no go.work/replace/vendor merges the dependency graphs.
docker run --rm --pull=never --name "$build" \
  -v "$repo:/src:ro" -v "$work:/work" \
  -v "$cache/modules:/go/pkg/mod" -v "$cache/build:/root/.cache/go-build" \
  -w /src "$go_image" sh -eu -c '
    test "$(go version | cut -d " " -f 3)" = go1.27.3
    timeout 300 go -C backend/compat/adder build -mod=readonly -o /work/aggro-adder ./cmd/aggro-adder
    timeout 300 go -C backend/compat/adder build -mod=readonly -o /work/fixture-peer ./testdata/fixture-peer
    timeout 300 go -C backend test -mod=readonly -race -c -o /work/native-projection.test ./internal/indexer
  '
# Neither the PostgreSQL namespace nor the test container has an external
# network route. Local trust is confined to this throwaway namespace/database.
docker run -d --pull=never --name "$pg" --network none \
  --tmpfs /var/lib/postgresql:rw,size=768m \
  -e POSTGRES_HOST_AUTH_METHOD=trust -e POSTGRES_DB=aggro_go_ci \
  --entrypoint /usr/local/bin/docker-entrypoint.sh "$pg_image" \
  postgres -c max_connections=30 >/dev/null
ready=false
for attempt in $(seq 1 60); do
  if docker exec "$pg" pg_isready -h 127.0.0.1 -U postgres -d aggro_go_ci >/dev/null 2>&1; then ready=true; break; fi
  sleep 0.25
done
if [ "$ready" != true ]; then echo 'Disposable PostgreSQL did not become TCP-ready.' >&2; exit 1; fi
docker run --rm --pull=never --name "$test" --network "container:$pg" \
  -v "$repo:/src:ro" -v "$work:/work:ro" -w /src/backend/internal/indexer \
  -e TEST_DATABASE_URL=postgresql://postgres@127.0.0.1:5432/aggro_go_ci \
  -e NATIVE_ADDER_BINARY=/work/aggro-adder -e NATIVE_ADDER_FIXTURE_PEER=/work/fixture-peer \
  "$go_image" /work/native-projection.test \
  -test.run '^TestNativeAdderProjectionREST$' -test.v -test.count=1 -test.timeout=180s

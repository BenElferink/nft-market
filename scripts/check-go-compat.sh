#!/bin/sh
# Isolated compatibility graphs; never merge them with backend via go.work.
set -eu
task_repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
go_cmd=${COMPAT_GO:-go}
export GOTOOLCHAIN=local GOWORK=off
case "${1:-}" in
  adder)
    task_module="$task_repo/backend/compat/adder"
    "$go_cmd" -C "$task_module" mod verify
    "$go_cmd" -C "$task_module" build -mod=readonly ./...
    "$go_cmd" -C "$task_module" test -mod=readonly -race -count=1 -timeout=5m ./... github.com/blinklabs-io/adder/input/utxorpc github.com/blinklabs-io/adder/event
    "$go_cmd" -C "$task_module" vet -mod=readonly ./...
    ;;
  dingo)
    "$go_cmd" -C "$task_repo/backend/compat/dingo" build -mod=readonly ./...
    DINGO_GO="$go_cmd" sh "$task_repo/deploy/local/dingo/test.sh"
    ;;
  *)
    echo 'usage: sh scripts/check-go-compat.sh adder|dingo' >&2
    exit 2
    ;;
esac

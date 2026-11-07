#!/bin/sh
set -eu
case "${1:-}" in
  api|broker|fee-authorizer|admin|baseline|operator|verify-release|console-password-hash)
    exec /app/backend "$@" ;;
  backup)
    shift
    exec /app/dbbackup "$@" ;;
  *)
    echo 'Expected a Render workload or named offline/operator command' >&2
    exit 2 ;;
esac

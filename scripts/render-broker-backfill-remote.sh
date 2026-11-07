#!/bin/sh
# Fixed, separately authorized backfill entrypoint; API command is only this path.
set -eu
set +x
[ "$#" -eq 0 ] || exit 2
# Keep the same approved UTC window, including an independent hard-stop margin.
latest_start=1794086585
finish_deadline=1794088500
now=$(/usr/bin/date +%s)
test "$now" -le "$latest_start"
test "$((now + 1855))" -lt "$finish_deadline"
test "$RENDER_SERVICE_ID" = srv-dbj2g18473hc73b07vr0
test "$RUNTIME_PLATFORM:$DATABASE_CONNECTION_MODE" = render:render-private-tls
test "$MARKET_IS_LIVE:$BROKER_MODE" = false:standby
test "$UTXORPC_ORIGINAL_CBOR_VERIFIED:$UTXORPC_METERING_VERIFIED" = false:false
test "$HISTORY_SOURCE:$NETWORK" = adder:mainnet
test "$DATABASE_SSL_SERVERNAME" = dpg-dbiv2bcs728c738d67f0-a
test "$EVIDENCE_ARCHIVE_ENABLED:$EVIDENCE_ARCHIVE_EVICTION_ENABLED" = true:false
test -z "${CONTRACT_RELEASE_FILE:-}${AWS_KMS_KEY_ARN:-}${BLOCKFROST_PROJECT_ID:-}${BLOCKFROST_FALLBACK_UNTIL:-}"
test -n "$UTXORPC_API_KEY"; test -n "$OGMIOS_API_KEY"; test -n "$KUPO_API_KEY"
# Parent-independent outer kill; only the ordinary child receives active flags.
exec /usr/bin/timeout --signal=TERM --kill-after=5s 1850s \
 /usr/bin/timeout --preserve-status --signal=TERM --kill-after=45s 1800s \
 /usr/bin/env AGGRO_BACKFILL_OPERATION=nft353-readonly-backfill-20261107-30m-v1 \
 BROKER_MODE=active UTXORPC_ORIGINAL_CBOR_VERIFIED=true UTXORPC_METERING_VERIFIED=true \
 MARKET_IS_LIVE=false /app/entrypoint broker >/dev/null 2>&1

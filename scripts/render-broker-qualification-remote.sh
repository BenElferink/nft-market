#!/bin/sh
# Installed immutable job script. No shell payload is sent through the Render API.
# No remote files, owner credentials, arbitrary SQL or new runtime mode are created.
set -eu
# Zero ships disarmed. A reviewed arming change must match admission expiresAt.
admission_deadline=1794088740
case "$#:${1:-}" in
  0:) exec /usr/bin/timeout --signal=TERM --kill-after=5s 240s /bin/sh /app/qualify-broker bounded ;;
  1:bounded) ;;
  *) exit 2 ;;
esac
umask 077
stage=preflight
trap 'printf "AGGRO_BROKER_FAIL:%s\n" "$stage"' 0
test "$(date +%s)" -lt "$admission_deadline"
test "$RUNTIME_PLATFORM" = render
test "$MARKET_IS_LIVE" = false
test "$BROKER_MODE" = standby
test "$UTXORPC_ORIGINAL_CBOR_VERIFIED" = false
test "$UTXORPC_METERING_VERIFIED" = false
test "$HISTORY_SOURCE" = adder
test "$NETWORK" = mainnet
test "$DATABASE_SSL_SERVERNAME" = dpg-dbiv2bcs728c738d67f0-a
test "$EVIDENCE_ARCHIVE_ENABLED" = true
test "$EVIDENCE_ARCHIVE_EVICTION_ENABLED" = false
test -z "${CONTRACT_RELEASE_FILE:-}${AWS_KMS_KEY_ARN:-}${BLOCKFROST_PROJECT_ID:-}${BLOCKFROST_FALLBACK_UNTIL:-}"
test -n "$UTXORPC_API_KEY"; test -n "$OGMIOS_API_KEY"; test -n "$KUPO_API_KEY"
test -x /usr/bin/timeout; test -x /usr/bin/psql
for binary in backend runtimecheck dbbackup aggro-adder entrypoint qualify-broker; do
  test -f "/app/$binary"; test ! -w "/app/$binary"
  binary_hash=$(sha256sum "/app/$binary" | cut -d' ' -f1)
  printf 'AGGRO_BROKER_BINARY_%s:%s\n' "$binary" "$binary_hash"
done
test "$SERVICE_CA_FILE" = /etc/secrets/ca.pem
test "$SERVICE_CERT_FILE" = /etc/secrets/service.pem
test "$SERVICE_KEY_FILE" = /etc/secrets/service.key
test -r "$SERVICE_CA_FILE"; test -r "$SERVICE_CERT_FILE"; test -r "$SERVICE_KEY_FILE"
/usr/bin/openssl verify -CAfile "$SERVICE_CA_FILE" "$SERVICE_CERT_FILE" >/dev/null 2>&1
test "$(openssl x509 -in "$SERVICE_CERT_FILE" -pubkey -noout 2>/dev/null | sha256sum | cut -d' ' -f1)" = "$(openssl pkey -in "$SERVICE_KEY_FILE" -pubout 2>/dev/null | sha256sum | cut -d' ' -f1)"
stage=identity
/app/runtimecheck --mode identity --account 374315430813 --role-arn arn:aws:iam::374315430813:role/aggro-render-broker --service-id srv-dbj2g18473hc73b07vr0 --workspace-id tea-dbiu4c2jnfac73bkd3n0 --environment-id evm-dbiv2bajnfac73bmtu50 >/dev/null 2>&1
printf 'AGGRO_BROKER_IDENTITY:verified\n'
sql() { PGDATABASE="$DATABASE_URL" PGSSLMODE=require PGCONNECT_TIMEOUT=10 PGAPPNAME=aggro-timed-qualification PGOPTIONS='-c default_transaction_read_only=on -c statement_timeout=10000 -c search_path=pg_catalog,operations' /usr/bin/timeout --kill-after=2s 12s /usr/bin/psql --dbname "$DATABASE_URL" -XAtq --set ON_ERROR_STOP=1 --command "$1" 2>/dev/null; }
stage=database
test "$(sql "SELECT (current_user='aggro_render_broker_login' AND session_user=current_user AND current_database()='aggro' AND current_setting('server_version_num')::int/10000=18 AND NOT pg_is_in_recovery() AND (SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()) AND family(inet_server_addr())=4 AND (inet_server_addr()<<inet '10.0.0.0/8' OR inet_server_addr()<<inet '172.16.0.0/12' OR inet_server_addr()<<inet '192.168.0.0/16') AND (SELECT count(*)=1 AND bool_and(id='provider-recovery-budget-v1' AND artifact_sha256='9ebdec58006fea068b5347c8a50814320f6cbf2bd0e8049266cdf46187281b70' AND base_sha256='21fda76ccd27d801f66cfa1239151b9c86d5ee75b7b4fb3c8c7ad0d01b2a4f66') FROM operations.forward_upgrades) AND NOT EXISTS(SELECT FROM operations.worker_leases WHERE name='chain-source:mainnet' AND lease_until>clock_timestamp())) IS TRUE")" = t
snapshot() { sql "SELECT json_build_object('cursor',(SELECT json_build_object('height',height,'slot',slot,'hash',block_hash,'watch',watch_hash,'covered',covered_slot) FROM operations.chain_history_cursor WHERE chain='cardano'),'sourceLive',EXISTS(SELECT FROM operations.worker_leases WHERE name='chain-source:mainnet' AND lease_until>clock_timestamp()),'ownedSessions',(SELECT coalesce(sum(active_sessions+blocked_expired_sessions),0) FROM operations.provider_admission_metrics() WHERE network='mainnet'),'jobs',(SELECT count(*) FROM operations.indexer_jobs),'finishedJobs',(SELECT count(*) FROM operations.indexer_jobs WHERE finished_at IS NOT NULL),'failedJobs',(SELECT count(*) FROM operations.queue_failures WHERE resolved_at IS NULL),'records',(SELECT count(*) FROM operations.evidence_archive_records),'pending',(SELECT count(*) FROM operations.evidence_archive_outbox WHERE state='pending'),'verified',(SELECT count(*) FROM operations.evidence_archive_outbox WHERE state='verified'),'failedBatches',(SELECT count(*) FROM operations.evidence_archive_batches WHERE state='failed'),'manifests',(SELECT count(*) FROM operations.evidence_archive_manifests),'manifestSample',COALESCE((SELECT json_agg(x) FROM (SELECT sha256,pack_object,pack_version_id,manifest_object,manifest_version_id,compressed_bytes,raw_bytes FROM operations.evidence_archive_manifests ORDER BY created_at DESC LIMIT 16)x),'[]'::json),'provider',COALESCE((SELECT json_agg(x) FROM (SELECT provider,sum(requests_admitted)::bigint AS requests,sum(sessions_admitted)::bigint AS sessions,sum(protocol_calls)::bigint AS calls,sum(protocol_messages)::bigint AS messages,sum(stream_events)::bigint AS events FROM operations.provider_admission_metrics() WHERE network='mainnet' GROUP BY provider ORDER BY provider)x),'[]'::json))"; }
stage=before
before=$(snapshot)
printf 'AGGRO_BROKER_BEFORE:%s\n' "$before"
stage=broker
test "$(date +%s)" -lt "$admission_deadline"
started=$(date +%s)
set +e
/usr/bin/env BROKER_MODE=active UTXORPC_ORIGINAL_CBOR_VERIFIED=true UTXORPC_METERING_VERIFIED=true MARKET_IS_LIVE=false /usr/bin/timeout --preserve-status --signal=TERM --kill-after=45s 120s /app/entrypoint broker >/dev/null 2>&1
status=$?
set -e
elapsed=$(($(date +%s)-started))
printf 'AGGRO_BROKER_EXIT:%s:%s\n' "$status" "$elapsed"
stage=after
after=$(snapshot)
printf 'AGGRO_BROKER_AFTER:%s\n' "$after"
test "$status" -eq 0
test "$elapsed" -ge 120; test "$elapsed" -le 165
trap - 0
printf 'AGGRO_BROKER_FINISHED:bounded\n'

#!/bin/sh
# Separate local qualification module only. No hosted dispatch or live providers.
set -eu
repo=$(CDPATH= cd -- "$(dirname -- "$0")/../../.." && pwd)
module="$repo/backend/compat/dingo"
go_cmd=${DINGO_GO:-go}
export GOTOOLCHAIN=local GOWORK=off
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s "$repo/deploy/local/dingo" -p 'test_*.py'
"$go_cmd" -C "$module" mod verify
"$go_cmd" -C "$module" test -mod=readonly -race -count=1 -timeout=5m ./...
"$go_cmd" -C "$module" vet -mod=readonly ./...
"$go_cmd" -C "$module" test -mod=readonly -race -count=1 -timeout=5m github.com/blinklabs-io/dingo/api/utxorpc -run '^(TestConnect_(ReadParams|ReadTip|FetchBlock|ReadUtxos|ReadUtxos_MultipleKeys|ReadUtxos_MissingKey|ReadTx|EvalTx|SubmitTx|FollowTip_RollbackEmitsReset|Beta_ReadParams|Beta_ReadTip)|TestServerRebindsAfterStop)$'
"$go_cmd" -C "$module" test -mod=readonly -race -count=1 -timeout=5m github.com/blinklabs-io/dingo/ledger -run '^(TestRollbackSameSlotCompetitorRestoresConsumedUtxo|TestRollbackSameSlotCompetitorWithoutAncestorFailsLoudly|TestRollbackBelowConsumedUtxoPruneFloorIsRefused|TestLedgerViewTreasuryValueSurvivesRestart|TestRollbackChainAndStateEmitsUndoEventsBeforeTruncating)$'
"$go_cmd" -C "$module" test -mod=readonly -race -count=1 -timeout=5m github.com/blinklabs-io/dingo/api/kupo -run '^(TestMatchesQueryAndQuantityEncoding|TestDatumAndScriptNotFound|TestImmutablePatterns)$'

"""Synthetic offline preparation/receipt tests; no provider, credentials or native work."""
from contextlib import redirect_stderr, redirect_stdout
import copy
from datetime import datetime, timedelta, timezone
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import socket
import stat
import subprocess
import tempfile
import unittest
import urllib.request
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location('provider_plan', Path(__file__).with_name('plan-provider-qualification.py'))
p = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(p)
BASE = datetime(2026, 10, 29, tzinfo=timezone.utc)
NOW = '2026-10-29T00:10:00.000000000Z'
H = 'd' * 64


def at(seconds):
    return (BASE + timedelta(seconds=seconds)).strftime('%Y-%m-%dT%H:%M:%SZ')


def from_ns(value):
    seconds, fraction = divmod(value, p.NS)
    return datetime.fromtimestamp(seconds, timezone.utc).strftime('%Y-%m-%dT%H:%M:%S') + f'.{fraction:09d}Z'


def ref(prefix, number):
    return prefix + '-' + f'{number:032x}'


def fixture(receipts=True):
    target = {'provider': 'ogmios', 'network': 'cardano-mainnet', 'networkMagic': 764824073,
              'accountRef': ref('account', 1), 'portRef': ref('port', 1), 'admissionScopeRef': ref('scope', 1)}
    release = {'sourceCommit': 'a' * 40, 'runtimeInputSHA256': 'b' * 64,
               'baselineIdentity': 'aggro-render-v1', 'baselineSHA256': 'c' * 64}
    consumers = [{'ref': ref('consumer', n), 'role': role, 'state': state,
                  'accountRef': target['accountRef'], 'portRef': target['portRef'],
                  'admissionScopeRef': target['admissionScopeRef'], 'observedAt': at(0), 'evidenceSHA256': H}
                 for n, role, state in [(1, 'source', 'active'), (2, 'qualification', 'planned')]]
    plan = {'preparedAt': at(0), 'reviewExpiresAt': at(3600), 'target': target, 'release': release,
            'inventory': {'complete': True, 'observedAt': at(0), 'evidenceSHA256': H, 'consumers': consumers},
            'contract': {'evidenceSHA256': H, 'observedAt': at(0), 'validThrough': at(7200),
                         'freeEligible': True, 'maximumAccountSessions': 1, 'admissionEnforced': True,
                         'revocationAvailable': None, 'accountingRetirementBoundSeconds': 60},
            'bounds': {'maximumAttempts': 16, 'maximumConcurrentDials': 1, 'maximumTrialSeconds': 900,
                       'cleanupSeconds': 60, 'sessionHoldMilliseconds': 8000,
                       'reconnectGraceMilliseconds': 2000, 'throttleCooldownSeconds': 30},
            'phases': [{'name': name, 'maximumAttempts': p.MIN_ATTEMPTS[name], 'maximumSeconds': 90}
                       for name in p.PHASES],
            'cleanup': {'ownerRef': ref('operator', 1), 'scope': 'owned-local-processes-and-sockets-only'},
            'authorization': {'approvalRef': ref('approval', 1), 'evidenceSHA256': H,
                              'approvedAt': at(0), 'expiresAt': at(3600)}}
    value = {'schemaVersion': 2, 'kind': 'ProviderQualificationPreparation', 'plan': plan,
             'receipts': {'complete': receipts, 'observations': []}}
    if not receipts:
        return value
    rows = value['receipts']['observations']
    for i, name in enumerate(p.PHASES):
        cursor = i * 100

        def add(kind, attempt, data):
            nonlocal cursor
            row = {'ref': ref('receipt', len(rows) + 1), 'planSHA256': p.fingerprint(plan),
                   'accountRef': target['accountRef'], 'portRef': target['portRef'],
                   'admissionScopeRef': target['admissionScopeRef'],
                   'runtimeInputSHA256': release['runtimeInputSHA256'], 'baselineSHA256': release['baselineSHA256'],
                   'baselineIdentity': release['baselineIdentity'],
                   'phase': name, 'attempt': attempt, 'kind': kind, 'holderRef': ref('holder', i * 10 + attempt),
                   'clockRef': ref('clock', 1), 'startedAt': at(cursor), 'finishedAt': at(cursor + 1),
                   'observedAt': at(cursor + 1), 'evidenceSHA256': H, 'claimedOrigin': 'native', 'data': data}
            rows.append(row)
            cursor += 2

        count = p.MIN_ATTEMPTS[name]
        for attempt in range(1, count + 1):
            rejected = count == 3 and attempt == 2
            add('connection-attempt', attempt, {'result': 'capacity-rejected' if rejected else 'accepted'})
            if rejected:
                cursor += 30
        if name not in ('identity', 'accounting-retirement'):
            add('logical-expiry', 1, {'expired': True})
        if name in ('crash-recovery', 'accounting-retirement'):
            add('local-eof', 1, {'eofObserved': True})
        if count == 3:
            add('provider-admission', 2, {'enforcedAccountLimit': 1, 'capacityRejectionReported': True})
        if name == 'accounting-retirement':
            add('accounting-retirement', 1, {'retired': True})
        add('replacement-ready', count, {'sameSocketProof': True, 'networkMagic': 764824073, 'currentSQLFence': True})
        for attempt in range(1, count + 1):
            add('cleanup', attempt, {'processStopped': True, 'localSocketClosed': True})
    return value


def rebind(value):
    for row in value['receipts']['observations']:
        row['planSHA256'] = p.fingerprint(value['plan'])


def assess(value):
    return p.build(value, H, NOW)


def observation(value, kind, phase='frozen-holder', attempt=None):
    return next(r for r in value['receipts']['observations']
                if r['phase'] == phase and r['kind'] == kind and (attempt is None or r['attempt'] == attempt))


def cross_phase_rejection(result='capacity-rejected', gap_ns=15 * p.NS, next_clock=None):
    value = fixture()
    rejected = observation(value, 'connection-attempt', attempt=3)
    rejected['data']['result'] = result
    ready = observation(value, 'replacement-ready')
    ready['attempt'] = 1
    ready['holderRef'] = observation(value, 'connection-attempt', attempt=1)['holderRef']
    rows = [r for r in value['receipts']['observations'] if r['phase'] == 'partitioned-holder']
    shift = p.stamp_ns(rejected['finishedAt']) + gap_ns - min(p.stamp_ns(r['startedAt']) for r in rows)
    for row in rows:
        for field in ('startedAt', 'finishedAt', 'observedAt'):
            row[field] = from_ns(p.stamp_ns(row[field]) + shift)
        if next_clock is not None:
            row['clockRef'] = next_clock
    return value


class ProviderPreparationTests(unittest.TestCase):
    def setUp(self):
        self.guards = [patch.object(socket, 'create_connection', side_effect=AssertionError('No network')),
                       patch.object(urllib.request, 'urlopen', side_effect=AssertionError('No HTTP')),
                       patch.object(subprocess, 'run', side_effect=AssertionError('No subprocess/auth'))]
        for guard in self.guards:
            guard.start()
        self.value = fixture()

    def tearDown(self):
        for guard in reversed(self.guards):
            guard.stop()

    def refused(self, value):
        with self.assertRaises(p.Refused):
            assess(value)

    def disarmed(self, result):
        for field in ('authenticityVerified', 'executionAuthorized', 'operatorApprovalVerified', 'physicalClosureProved',
                      'accountingRetirementProved', 'nativeQualificationPassed', 'profileQualified',
                      'cutoverAuthorized', 'sourceMutationAuthorized'):
            self.assertIs(result[field], False)

    def test_nft343_ready_before_own_dial_is_refused(self):
        value = fixture()
        observation(value, 'replacement-ready').update(startedAt=at(200), finishedAt=at(201), observedAt=at(201))
        self.refused(value)

    def test_nft343_ready_after_dial_exact_boundary_and_minus_one_nanosecond(self):
        value = fixture()
        ready = observation(value, 'replacement-ready')
        end = observation(value, 'connection-attempt', attempt=3)['finishedAt']
        ready.update(startedAt=end, finishedAt=end, observedAt=end)
        self.disarmed(assess(value))
        ready['startedAt'] = from_ns(p.stamp_ns(end) - 1)
        self.refused(value)

    def test_nft343_cleanup_follows_owned_ready_at_exact_boundary(self):
        value = fixture()
        cleanup = observation(value, 'cleanup', 'identity')
        cleanup.update(startedAt=at(1), finishedAt=at(2), observedAt=at(2))
        self.refused(value)
        end = observation(value, 'replacement-ready', 'identity')['finishedAt']
        cleanup.update(startedAt=end, finishedAt=end, observedAt=end)
        self.disarmed(assess(value))
        cleanup['startedAt'] = from_ns(p.stamp_ns(end) - 1)
        self.refused(value)

    def test_nft343_all_post_dial_observations_have_linked_causality(self):
        for phase, kind, attempt in [('frozen-holder', 'logical-expiry', 1), ('crash-recovery', 'local-eof', 1),
                                     ('frozen-holder', 'provider-admission', 2), ('accounting-retirement', 'accounting-retirement', 1)]:
            value = fixture()
            row = observation(value, kind, phase, attempt)
            start = observation(value, 'connection-attempt', phase, attempt)['startedAt']
            row.update(startedAt=start, finishedAt=start, observedAt=start)
            with self.subTest(kind=kind): self.refused(value)

    def test_nft343_cross_clock_ready_and_owned_activity_stay_unknown(self):
        value = fixture()
        ready = observation(value, 'replacement-ready')
        ready.update(clockRef=ref('clock', 2), startedAt=at(200), finishedAt=at(201), observedAt=at(201))
        result = assess(value)
        self.disarmed(result)
        gaps = result['receiptAssessment']['acceptanceGaps']
        self.assertIn('receipt.linked-observation-order-cross-clock-unknown', gaps)
        self.assertIn('receipt.cleanup-order-cross-clock-unknown', gaps)
        self.assertFalse(result['receiptAssessment']['ownedLocalCleanupReported'])
        self.assertEqual(observation({'receipts': {'observations': result['receiptAssessment']['observations']}}, 'replacement-ready'), ready)

    def test_nft343_unknown_activity_cannot_hide_comparable_cleanup_inversion(self):
        value = fixture()
        ready = observation(value, 'replacement-ready', 'identity')
        ready['clockRef'] = ref('clock', 2)
        local = copy.deepcopy(ready)
        local.update(ref=ref('receipt', 999), kind='local-eof', clockRef=ref('clock', 1),
                     startedAt=at(3), finishedAt=at(4), observedAt=at(4), data={'eofObserved': True})
        value['receipts']['observations'].append(local)
        observation(value, 'cleanup', 'identity').update(startedAt=at(1), finishedAt=at(2), observedAt=at(2))
        self.refused(value)

    def test_nft344_shared_cooldown_crosses_phase_boundaries_for_both_rejections(self):
        for category in ('capacity-rejected', 'rate-limited'):
            with self.subTest(category=category): self.refused(cross_phase_rejection(category))

    def test_nft344_cross_phase_cooldown_exact_boundary_and_minus_one_nanosecond(self):
        for category in ('capacity-rejected', 'rate-limited'):
            with self.subTest(category=category):
                self.disarmed(assess(cross_phase_rejection(category, 30 * p.NS)))
                self.refused(cross_phase_rejection(category, 30 * p.NS - 1))

    def test_nft344_cross_phase_independent_clock_retains_unknown(self):
        for category in ('capacity-rejected', 'rate-limited'):
            value = cross_phase_rejection(category, next_clock=ref('clock', 2))
            result = assess(value)
            self.disarmed(result)
            self.assertIn('receipt.cooldown-cross-clock-unknown', result['receiptAssessment']['acceptanceGaps'])
            self.assertIsNone(result['receiptAssessment']['observedTrialNanoseconds'])

    def test_nft344_intermediate_unknown_clock_cannot_erase_known_cooldown(self):
        value = cross_phase_rejection()
        observation(value, 'connection-attempt', 'partitioned-holder', 1)['clockRef'] = ref('clock', 2)
        self.refused(value)

    def test_nft344_non_throttled_phase_end_has_no_new_cooldown(self):
        value = cross_phase_rejection('accepted')
        self.disarmed(assess(value))

    def test_complete_synthetic_preparation_never_qualifies_or_authorizes(self):
        result = assess(self.value)
        self.assertTrue(result['readyForReview'])
        self.assertEqual(result['preparationGaps'], [])
        for field in ('authenticityVerified', 'executionAuthorized', 'operatorApprovalVerified', 'physicalClosureProved',
                      'accountingRetirementProved', 'nativeQualificationPassed', 'profileQualified',
                      'cutoverAuthorized', 'sourceMutationAuthorized'):
            self.assertIs(result[field], False)
        self.assertEqual(result['source'], 'imported')
        self.assertEqual(result['receiptAssessment']['knownConnectionAttempts'], 12)
        self.assertEqual(result['receiptAssessment']['referencedAttemptLowerBound'], 12)
        self.assertTrue(result['receiptAssessment']['ownedLocalCleanupReported'])
        self.assertEqual(result['receiptAssessment']['acceptanceGaps'], ['imported-observations-require-independent-native-review'])
        self.assertIn('external-operator-approval-verification-required', result['preExecutionBlockers'])
        self.assertEqual(self.value, fixture())

    def test_receipts_are_not_required_to_prepare_a_proposal(self):
        result = assess(fixture(False))
        self.assertTrue(result['readyForReview'])
        self.assertEqual(result['receiptAssessment']['knownConnectionAttempts'], 0)
        self.assertIsNone(result['receiptAssessment']['observedTrialNanoseconds'])
        self.assertIsNone(result['receiptAssessment']['ownedLocalCleanupReported'])
        self.assertIn('receipt.partitioned-holder.provider-boundary-missing', result['receiptAssessment']['acceptanceGaps'])

    def test_unknowns_stay_unknown_and_block_review_or_execution(self):
        value = fixture(False)
        for field in value['plan']['release']:
            value['plan']['release'][field] = None
        value['plan']['inventory']['complete'] = None
        value['plan']['target']['admissionScopeRef'] = None
        value['plan']['authorization'] = dict.fromkeys(value['plan']['authorization'])
        value['plan']['bounds'] = dict.fromkeys(value['plan']['bounds'])
        value['plan']['contract'] = dict.fromkeys(value['plan']['contract'])
        result = assess(value)
        self.assertFalse(result['readyForReview'])
        self.assertIsNone(result['plan']['bounds']['maximumAttempts'])
        self.assertIn('inventory.account-port-consumers-incomplete', result['preExecutionBlockers'])
        self.assertIn('authorization.approvalRef-unknown', result['preExecutionBlockers'])

    def test_fresh_baseline_binding_is_retained_without_authenticating_it(self):
        result = assess(self.value)
        self.assertEqual(result['schemaVersion'], 2)
        self.assertEqual(result['plan']['release']['baselineIdentity'], 'aggro-render-v1')
        self.assertEqual(result['plan']['release']['baselineSHA256'], 'c' * 64)
        for row in result['receiptAssessment']['observations']:
            self.assertEqual(row['baselineIdentity'], 'aggro-render-v1')
            self.assertEqual(row['baselineSHA256'], 'c' * 64)
        self.disarmed(result)

    def test_missing_baseline_receipt_remains_a_preparation_gap(self):
        value = fixture()
        for field in ('baselineIdentity', 'baselineSHA256'):
            value['plan']['release'][field] = None
            for row in value['receipts']['observations']:
                row[field] = None
        rebind(value)
        result = assess(value)
        self.assertFalse(result['readyForReview'])
        for field in ('baselineIdentity', 'baselineSHA256'):
            self.assertIn('release.' + field + '-unknown', result['preparationGaps'])
        self.disarmed(result)

    def test_removed_migration_contract_and_wrong_baseline_are_refused(self):
        value = fixture()
        value['schemaVersion'] = 1
        self.refused(value)
        for location in ('release', 'observation'):
            value = fixture()
            target = value['plan']['release'] if location == 'release' else value['receipts']['observations'][0]
            target['migration041SHA256'] = target.pop('baselineSHA256')
            rebind(value)
            with self.subTest(location=location):
                self.refused(value)
        for field, replacement in [('baselineIdentity', 'aggro-render-v2'),
                                   ('baselineIdentity', True), ('baselineSHA256', 'C' * 64),
                                   ('baselineSHA256', 'c' * 63)]:
            value = fixture()
            value['plan']['release'][field] = replacement
            for row in value['receipts']['observations']:
                row[field] = replacement
            rebind(value)
            with self.subTest(field=field, replacement=replacement):
                self.refused(value)

    def test_independent_or_unknown_admission_stores_never_coordinate(self):
        for scope in (None, ref('scope', 2)):
            value = fixture(False)
            value['plan']['inventory']['consumers'][0]['admissionScopeRef'] = scope
            result = assess(value)
            self.assertFalse(result['readyForReview'])
            expected = 'consumer.admissionScopeRef-unknown' if scope is None else 'inventory.independent-admission-stores'
            self.assertIn(expected, result['preparationGaps'])

    def test_inventory_must_account_for_source_and_qualification_consumer(self):
        for role in ('source', 'qualification'):
            value = fixture(False)
            value['plan']['inventory']['consumers'] = [c for c in value['plan']['inventory']['consumers'] if c['role'] != role]
            self.assertFalse(assess(value)['readyForReview'])

    def test_duplicate_consumers_or_other_accounts_ports_are_refused(self):
        for field, replacement in [('accountRef', ref('account', 2)), ('portRef', ref('port', 2)), ('ref', ref('consumer', 2))]:
            value = fixture(False)
            value['plan']['inventory']['consumers'][0][field] = replacement
            with self.subTest(field=field): self.refused(value)

    def test_contract_reference_and_each_original_observation_keep_their_age(self):
        value = fixture(False)
        value['plan']['contract']['observedAt'] = '2026-10-27T00:00:00Z'
        value['plan']['inventory']['consumers'][0]['observedAt'] = '2026-10-27T00:00:00Z'
        result = assess(value)
        self.assertIn('contract.observation-stale', result['preparationGaps'])
        self.assertIn('consumer.observation-stale', result['preparationGaps'])
        self.assertEqual(result['plan']['contract']['observedAt'], '2026-10-27T00:00:00Z')
        self.assertEqual(result['generatedAt'], NOW)

    def test_freshness_boundary_is_exact_not_rounded(self):
        value = fixture(False)
        edge = p.stamp_ns(NOW) - 86400 * p.NS
        value['plan']['inventory']['observedAt'] = from_ns(edge)
        self.assertNotIn('inventory.observation-stale', assess(value)['preparationGaps'])
        value['plan']['inventory']['observedAt'] = from_ns(edge - 1)
        self.assertIn('inventory.observation-stale', assess(value)['preparationGaps'])

    def test_entitlement_enforcement_and_authorization_are_separate_blockers(self):
        value = fixture(False)
        value['plan']['contract']['freeEligible'] = False
        value['plan']['contract']['admissionEnforced'] = None
        value['plan']['authorization']['evidenceSHA256'] = None
        result = assess(value)
        self.assertIn('contract.current-free-entitlement-unverified', result['preExecutionBlockers'])
        self.assertIn('contract.provider-enforcement-or-revocation-unestablished', result['preExecutionBlockers'])
        self.assertIn('authorization.evidenceSHA256-unknown', result['preExecutionBlockers'])

    def test_paid_limits_and_conflicting_network_are_outside_contract(self):
        for section, field, replacement in [('contract', 'maximumAccountSessions', 2), ('target', 'networkMagic', 1),
                                            ('target', 'network', 'cardano-preprod'), ('target', 'provider', 'kupo')]:
            value = fixture(False); value['plan'][section][field] = replacement
            with self.subTest(field=field): self.refused(value)

    def test_fixed_diagnostics_and_narrow_refs_refuse_urls_commands_or_credentials(self):
        for field in ('url', 'command', 'token', 'key', 'environment', 'execute', 'qualified'):
            value = fixture(False); value['plan'][field] = 'PRIVATE_SENTINEL'
            self.refused(value)
        for bad in ('https://private.invalid', 'account-secret-token', 'curl example', 'account-' + 'a' * 64):
            value = fixture(False); value['plan']['target']['accountRef'] = bad
            self.refused(value)

    def test_utc_nanoseconds_are_exact_and_formats_are_strict(self):
        self.assertEqual(p.stamp_ns('2026-10-29T00:00:00.000000001Z') - p.stamp_ns(at(0)), 1)
        for bad in ('2026-10-29T00:00:00+00:00', '2026-10-29T00:00:00.0000000001Z', '2026-02-30T00:00:00Z',
                    '2026-10-29T00:00:00.١Z', True, 1):
            with self.subTest(bad=bad), self.assertRaises(p.Refused): p.stamp_ns(bad)

    def test_expiry_and_plan_clock_inversions_refuse_even_one_nanosecond(self):
        for prepared, expires in [('2026-10-29T00:10:00.000000001Z', at(3600)), (at(0), NOW),
                                  (at(0), '2026-10-30T00:00:00.000000001Z')]:
            value = fixture(False); value['plan']['preparedAt'] = prepared; value['plan']['reviewExpiresAt'] = expires
            self.refused(value)

    def test_proposed_attempt_time_and_cleanup_hard_caps(self):
        for field, number in [('maximumAttempts', 17), ('maximumConcurrentDials', 2), ('maximumTrialSeconds', 901),
                              ('cleanupSeconds', 121), ('sessionHoldMilliseconds', 8001),
                              ('reconnectGraceMilliseconds', 1999), ('throttleCooldownSeconds', 29)]:
            value = fixture(False); value['plan']['bounds'][field] = number
            with self.subTest(field=field): self.refused(value)

    def test_partial_known_bound_subtotals_do_not_treat_unknown_as_zero(self):
        for field, number in [('maximumAttempts', 11), ('maximumTrialSeconds', 400)]:
            value = fixture(False)
            value['plan']['bounds'][field] = number
            value['plan']['phases'][0]['maximumAttempts' if field == 'maximumAttempts' else 'maximumSeconds'] = None
            self.refused(value)
        value = fixture(False); value['plan']['bounds']['maximumTrialSeconds'] = None
        for phase in value['plan']['phases'][:3]: phase['maximumSeconds'] = 300
        value['plan']['phases'][3]['maximumSeconds'] = None
        self.refused(value)
        value = fixture(False)
        for phase in value['plan']['phases']: phase['maximumSeconds'] = None
        value['plan']['bounds']['cleanupSeconds'] = None
        value['plan']['bounds']['maximumTrialSeconds'] = 121  # Known lease/grace + three cooldown windows +1s cleanup need122s.
        self.refused(value)

    def test_trial_cleanup_budget_exact_boundary(self):
        value = fixture(False)
        value['plan']['bounds']['maximumTrialSeconds'] = 510  # five90s phases plus60s cleanup.
        self.assertTrue(assess(value)['readyForReview'])
        value['plan']['bounds']['maximumTrialSeconds'] = 509
        self.refused(value)

    def test_each_phase_is_distinct_and_a_frozen_receipt_cannot_fill_partition(self):
        value = copy.deepcopy(self.value)
        value['receipts']['observations'] = [r for r in value['receipts']['observations'] if r['phase'] != 'partitioned-holder']
        result = assess(value)
        self.assertIn('receipt.partitioned-holder.provider-boundary-missing', result['receiptAssessment']['acceptanceGaps'])
        self.assertNotIn('receipt.frozen-holder.provider-boundary-missing', result['receiptAssessment']['acceptanceGaps'])
        value = fixture(False); value['plan']['phases'][3]['name'] = 'frozen-holder'
        self.refused(value)

    def test_imported_native_claims_and_hashes_never_authenticate(self):
        result = assess(self.value)
        self.assertTrue(all(r['claimedOrigin'] == 'native' for r in result['receiptAssessment']['observations']))
        self.assertFalse(result['authenticityVerified'] or result['nativeQualificationPassed'] or result['operatorApprovalVerified'])
        value = copy.deepcopy(self.value); value['receipts']['observations'][0]['nativeVerified'] = True
        self.refused(value)

    def test_tampered_receipt_target_release_scope_or_plan_binding_is_refused(self):
        for field, replacement in [('planSHA256', 'f' * 64), ('accountRef', ref('account', 2)),
                                   ('portRef', ref('port', 2)), ('admissionScopeRef', ref('scope', 2)),
                                   ('runtimeInputSHA256', 'f' * 64), ('baselineIdentity', None), ('baselineSHA256', 'f' * 64)]:
            value = copy.deepcopy(self.value); value['receipts']['observations'][0][field] = replacement
            with self.subTest(field=field): self.refused(value)

    def test_attempt_receipts_count_once_and_missing_attempts_remain_gaps(self):
        value = copy.deepcopy(self.value)
        row = copy.deepcopy(observation(value, 'connection-attempt'))
        row['ref'] = ref('receipt', 100)
        value['receipts']['observations'].append(row)
        self.refused(value)
        value = copy.deepcopy(self.value)
        value['receipts']['observations'].remove(observation(value, 'connection-attempt', attempt=2))
        result = assess(value)
        self.assertEqual(result['receiptAssessment']['knownConnectionAttempts'], 11)
        self.assertEqual(result['receiptAssessment']['referencedAttemptLowerBound'], 12)
        self.assertIn('receipt.connection-attempt-missing', result['receiptAssessment']['acceptanceGaps'])
        self.assertIn('receipt.attempt-sequence-incomplete', result['receiptAssessment']['acceptanceGaps'])

    def test_retry_attempt_cannot_evade_phase_or_aggregate_caps(self):
        value = copy.deepcopy(self.value); observation(value, 'connection-attempt', attempt=3)['attempt'] = 4
        self.refused(value)
        value = copy.deepcopy(self.value); value['plan']['bounds']['maximumAttempts'] = 12
        rebind(value); self.assertTrue(assess(value)['readyForReview'])
        value['plan']['bounds']['maximumAttempts'] = 11; rebind(value); self.refused(value)

    def test_eof_expiry_and_replacement_success_do_not_replace_remote_evidence(self):
        value = copy.deepcopy(self.value)
        value['receipts']['observations'] = [r for r in value['receipts']['observations']
                                             if r['kind'] not in ('provider-admission', 'provider-revocation', 'accounting-retirement')]
        gaps = assess(value)['receiptAssessment']['acceptanceGaps']
        self.assertIn('receipt.frozen-holder.provider-boundary-missing', gaps)
        self.assertIn('receipt.accounting-retirement.accounting-retirement-missing', gaps)

    def test_generic_429_or_accepted_socket_cannot_claim_capacity_enforcement(self):
        for category in ('rate-limited', 'accepted'):
            value = copy.deepcopy(self.value)
            observation(value, 'connection-attempt', attempt=2)['data']['result'] = category
            self.refused(value)

    def test_same_socket_proof_and_current_fence_are_independent(self):
        for field in ('sameSocketProof', 'currentSQLFence', 'networkMagic'):
            value = copy.deepcopy(self.value)
            observation(value, 'replacement-ready')['data'][field] = None
            self.assertIn('receipt.frozen-holder.replacement-ready-unestablished', assess(value)['receiptAssessment']['acceptanceGaps'])
        value = copy.deepcopy(self.value); observation(value, 'replacement-ready')['data']['networkMagic'] = 1
        self.refused(value)

    def test_observation_times_are_preserved_and_not_refreshed(self):
        value = copy.deepcopy(self.value)
        row = value['receipts']['observations'][0]
        row.update(startedAt='2026-10-27T00:00:00Z', finishedAt='2026-10-27T00:00:00Z', observedAt='2026-10-27T00:00:00Z', clockRef=ref('clock', 2))
        result = assess(value)
        self.assertIn('receipt.observation-stale', result['receiptAssessment']['acceptanceGaps'])
        self.assertEqual(result['receiptAssessment']['observations'][0]['observedAt'], row['observedAt'])
        self.assertIsNone(result['receiptAssessment']['observedTrialNanoseconds'])

    def test_independent_clocks_do_not_create_a_false_order_or_total(self):
        value = copy.deepcopy(self.value)
        rows = [r for r in value['receipts']['observations'] if r['phase'] == 'identity']
        for row in rows:
            row['clockRef'] = ref('clock', 2)
            row['startedAt'] = '2026-10-29T00:09:00.000000001Z'
            row['finishedAt'] = '2026-10-29T00:09:00.000000002Z'
            row['observedAt'] = '2026-10-29T00:09:00.000000002Z'
        # Within this clock preserve its own attempt→ready→cleanup ordering.
        rows[1]['startedAt'] = rows[0]['finishedAt']
        rows[2]['startedAt'] = rows[0]['finishedAt']
        result = assess(value)
        self.assertIsNone(result['receiptAssessment']['observedTrialNanoseconds'])
        self.assertIsNotNone(result['receiptAssessment']['knownElapsedLowerBoundNanoseconds'])
        self.assertIn('receipt.aggregate-duration-unknown', result['receiptAssessment']['acceptanceGaps'])

    def test_exact_phase_duration_overrun_and_shortened_shared_cooldown_refuse(self):
        value = copy.deepcopy(self.value)
        value['plan']['phases'][2]['maximumSeconds'] = 40
        rebind(value); self.refused(value)
        value = copy.deepcopy(self.value)
        row = observation(value, 'connection-attempt', attempt=3)
        previous = observation(value, 'connection-attempt', attempt=2)
        row['startedAt'] = previous['finishedAt']
        row['finishedAt'] = previous['finishedAt']; row['observedAt'] = previous['finishedAt']
        self.refused(value)

    def test_observed_trial_including_cleanup_has_exact_nanosecond_cap(self):
        value = copy.deepcopy(self.value)
        rows = [r for r in value['receipts']['observations'] if r['phase'] == 'accounting-retirement']
        difference = p.stamp_ns(at(900)) - max(p.stamp_ns(r['finishedAt']) for r in rows)
        for row in rows:
            for field in ('startedAt', 'finishedAt', 'observedAt'):
                row[field] = from_ns(p.stamp_ns(row[field]) + difference)
        result = p.build(value, H, at(1000))
        self.assertEqual(result['receiptAssessment']['observedTrialNanoseconds'], str(900 * p.NS))
        for row in rows:
            for field in ('startedAt', 'finishedAt', 'observedAt'):
                row[field] = from_ns(p.stamp_ns(row[field]) + 1)
        with self.assertRaises(p.Refused): p.build(value, H, at(1000))

    def test_all_owned_cleanup_intervals_share_one_bounded_cleanup_reserve(self):
        value = copy.deepcopy(self.value)
        value['plan']['bounds']['cleanupSeconds'] = 12
        rebind(value)
        self.assertTrue(assess(value)['receiptAssessment']['ownedLocalCleanupReported'])
        value['plan']['bounds']['cleanupSeconds'] = 11
        rebind(value)
        self.refused(value)

    def test_cleanup_is_per_owned_holder_not_global_boolean(self):
        value = copy.deepcopy(self.value)
        observation(value, 'cleanup', attempt=3)['data']['localSocketClosed'] = None
        result = assess(value)
        self.assertFalse(result['receiptAssessment']['ownedLocalCleanupReported'])
        self.assertIn('receipt.owned-local-cleanup-incomplete', result['receiptAssessment']['acceptanceGaps'])
        value = copy.deepcopy(self.value)
        row = observation(value, 'cleanup', attempt=3)
        row.update(startedAt=at(200), finishedAt=at(201), observedAt=at(201))
        self.refused(value)

    def test_receipt_nanosecond_inversion_and_future_timestamp_do_not_pass(self):
        value = copy.deepcopy(self.value)
        row = value['receipts']['observations'][0]
        row['startedAt'] = '2026-10-29T00:00:01.000000001Z'
        self.refused(value)
        value = copy.deepcopy(self.value); value['receipts']['observations'][0]['observedAt'] = '2026-10-29T00:10:00.000000001Z'
        self.assertIn('receipt.observation-future', assess(value)['receiptAssessment']['acceptanceGaps'])

    def test_count_and_numeric_types_are_bounded(self):
        for value in (True, 1.0, -1, 17):
            v = fixture(False); v['plan']['bounds']['maximumAttempts'] = value
            self.refused(v)
        value = copy.deepcopy(self.value); value['receipts']['observations'] *= 3
        self.refused(value)
        value = fixture(False); value['plan']['inventory']['consumers'] *= 9
        self.refused(value)

    def test_json_rejects_duplicates_float_nonfinite_and_invalid_utf8(self):
        for raw in (b'{"a":1,"a":2}', b'{"a":1.0}', b'{"a":NaN}', b'{"a":1e3}', b'\xff',
                    p.canonical(fixture(False)).decode().encode('utf-16')):
            with self.subTest(raw=raw), self.assertRaises(p.Refused): p.parse(raw)


class ProviderPreparationCLITests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name).resolve()
        self.input = self.root / 'input.json'
        self.output = self.root / 'output.json'
        self.raw = p.canonical(fixture(False))
        self.input.write_bytes(self.raw)
        self.sha = hashlib.sha256(self.raw).hexdigest()

    def tearDown(self):
        self.tmp.cleanup()

    def run_cli(self, args=None):
        out, err = io.StringIO(), io.StringIO()
        arguments = ['--input', str(self.input), '--input-sha256', self.sha, '--out', str(self.output)] if args is None else args
        with patch.object(p, 'now_stamp', return_value=NOW), redirect_stdout(out), redirect_stderr(err), \
             patch.object(socket, 'create_connection', side_effect=AssertionError('No network')), \
             patch.object(subprocess, 'run', side_effect=AssertionError('No auth/subprocess')):
            try:
                result = p.main(arguments)
            except SystemExit as error:
                result = error.code
        return result, out.getvalue(), err.getvalue()

    def test_cli_writes_exclusive_0600_output_and_raw_input_hash(self):
        self.assertEqual(self.run_cli()[0], 0)
        result = json.loads(self.output.read_bytes())
        self.assertEqual(result['inputSHA256'], self.sha)
        self.assertEqual(stat.S_IMODE(self.output.stat().st_mode), 0o600)
        first = self.output.read_bytes()
        self.assertEqual(self.run_cli()[0], 2)
        self.assertEqual(self.output.read_bytes(), first)

    def test_cli_wrong_hash_malformed_or_oversized_input_leaves_no_output(self):
        for raw in (b'{"token":"PRIVATE_SENTINEL"}', b'{"a":1,"a":2}', b' ' * (p.MAX_INPUT + 1)):
            self.input.write_bytes(raw); self.sha = hashlib.sha256(raw).hexdigest()
            code, stdout, stderr = self.run_cli()
            self.assertEqual(code, 2)
            self.assertNotIn('PRIVATE_SENTINEL', stdout + stderr)
            self.assertFalse(self.output.exists())
        self.input.write_bytes(self.raw); self.sha = '0' * 64
        self.assertEqual(self.run_cli()[0], 2)
        self.assertFalse(self.output.exists())

    def test_cli_rejects_input_output_and_parent_symlinks(self):
        actual = self.root / 'actual.json'; self.input.rename(actual); self.input.symlink_to(actual)
        self.assertEqual(self.run_cli()[0], 2)
        self.input.unlink(); self.input.write_bytes(self.raw)
        self.output.symlink_to(actual)
        self.assertEqual(self.run_cli()[0], 2)
        self.assertEqual(actual.read_bytes(), self.raw)
        self.output.unlink()
        directory = self.root / 'dir'; directory.mkdir()
        link = self.root / 'linked'; link.symlink_to(directory, target_is_directory=True)
        self.output = link / 'output.json'
        self.assertEqual(self.run_cli()[0], 2)
        self.assertFalse((directory / 'output.json').exists())

    def test_cli_refuses_fifo_directory_and_relative_paths_without_blocking(self):
        self.input.unlink(); os.mkfifo(self.input)
        self.assertEqual(self.run_cli()[0], 2)
        self.input.unlink(); self.input.mkdir()
        self.assertEqual(self.run_cli()[0], 2)
        self.input = Path('relative-input.json')
        self.assertEqual(self.run_cli()[0], 2)

    def test_cli_has_no_network_execution_credential_or_clock_override_mode(self):
        for flag in ('--capture-native', '--execute', '--token', '--endpoint', '--now'):
            code, stdout, stderr = self.run_cli([flag, 'PRIVATE_SENTINEL'])
            self.assertEqual(code, 2)
            self.assertNotIn('PRIVATE_SENTINEL', stdout + stderr)
            self.assertFalse(self.output.exists())


if __name__ == '__main__':
    unittest.main()

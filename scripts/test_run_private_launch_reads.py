#!/usr/bin/env python3
"""NFT-273 synthetic contracts and fake transports only; never reads live credentials."""
import base64
from copy import deepcopy
from datetime import datetime, timedelta, timezone
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import socket
import signal
import ssl
import stat
import tempfile
import threading
import time
import unittest
from unittest.mock import patch
import contextlib

spec = importlib.util.spec_from_file_location('private_reads', Path(__file__).with_name('run-private-launch-reads.py'))
driver = importlib.util.module_from_spec(spec); spec.loader.exec_module(driver)
SHA = 'a' * 64
NOW = datetime(2026, 10, 25, 10, tzinfo=timezone.utc)
UID = '00000000-0000-4000-8000-000000000273'


def row(wallet=False):
    policy = 'b' * 56
    return {'id': 'synthetic-listing', 'chain': None if wallet else 'cardano', 'venue': 'jpg-v3',
            'seller': 'addr1' + 'q' * 55, 'priceLovelace': '9007199254740993',
            'asset': {'unit': policy + '00', 'policyId': policy, 'assetName': '00', 'quantity': '1'},
            'utxo': {'txHash': 'c' * 64, 'index': 1}, 'collectionPolicyId': policy}


def fixture(now=NOW):
    at = driver.utc(now - timedelta(seconds=5))
    selected = []
    for key, search in [('popular-key', 'independent-a'), ('unique-key', 'independent-b')]:
        selected.append({'id': key, 'path': '/listings/page?limit=1&asOf=1234&q=' + search, 'evidenceSHA256': SHA,
                         'expected': {'rows': [row()], 'asOf': 1234, 'hasMore': False, 'nextCursor': None}})
    selected.append({'id': 'wallet-key', 'path': '/wallet/cardano/listings?address=addr1' + 'q' * 55, 'evidenceSHA256': SHA,
                     'expected': {'rows': [row(True)], 'asOf': None, 'hasMore': None, 'nextCursor': None}})
    packet = {'schemaVersion': 1, 'runId': UID, 'driverSHA256': hashlib.sha256(Path(driver.__file__).read_bytes()).hexdigest(),
              'proposalSHA256': SHA, 'releaseRevision': 'd' * 40,
              'api': {'resource': driver.API, 'uid': driver.API_UID, 'createTime': '2026-10-24T18:00:00Z',
                      'revision': driver.API + '/revisions/aggro-run-api-synthetic', 'revisionUID': UID,
                      'uri': driver.API_URI, 'image': driver.REGISTRY + 'public-api@sha256:' + 'e' * 64,
                      'minInstances': 0, 'maxInstances': 1, 'concurrency': 2, 'poolSize': 2,
                      'observedAt': at, 'evidenceSHA256': SHA},
              'sql': {'resource': driver.SQL, 'connectionName': driver.SQL_CONNECTION, 'createTime': driver.SQL_CREATED,
                      'databaseOID': 123, 'maxConnections': 150, 'observedAt': at, 'evidenceSHA256': SHA},
              'route': {'vip': '199.36.153.8', 'namespaceUID': UID, 'jobUID': UID, 'podUID': UID, 'serviceAccountUID': UID,
                        'serviceAccountEmail': driver.GSA, 'observedAt': at, 'evidenceSHA256': SHA},
              'approvals': {**{key: SHA for key in driver.APPROVALS}, 'maximumExperimentUsd': '1.00'},
              'window': {'startsAt': driver.utc(now - timedelta(seconds=10)), 'expiresAt': driver.utc(now + timedelta(seconds=100))},
              'limits': {'maxRequests': 100, 'concurrency': 1, 'requestsPerSecond': '1000', 'perRequestSeconds': 1,
                         'maxResponseBytes': driver.MAX_BODY, 'trafficSeconds': 30, 'cleanupReserveSeconds': 9},
              'selectors': selected,
              'phases': [{'kind': kind, 'requests': 1, 'maxSeconds': 3, 'selectors': ['wallet-key' if kind == 'wallet' else 'unique-key' if kind == 'unique' else 'popular-key']} for kind in driver.KINDS]}
    proposal = {'schemaVersion': 1, 'kind': 'AggroLaunchQualificationProposal', 'execution': 'not-authorized', 'profileQualified': False,
                'input': {'release': {'revision': packet['releaseRevision'], 'apiImage': packet['api']['image']},
                          'sql': {'resource': driver.SQL, 'connectionName': driver.SQL_CONNECTION, 'createTime': driver.SQL_CREATED},
                          'apiObserved': {'serviceUID': driver.API_UID}, 'proposal': {'apiMaxInstances': 1, 'apiConcurrency': 2},
                          'workload': {'maxRequests': 1000, 'maxConcurrency': 2, 'trafficSeconds': 60, 'totalSeconds': 120,
                                       'requestsPerSecond': '1000', 'distinctKeys': 10, 'selectorEvidenceSha256': SHA},
                          'funding': {'maximumExperimentUsd': '2', 'expiresAt': packet['window']['expiresAt']}}}
    packet['proposalSHA256'] = hashlib.sha256(driver.canonical(proposal)).hexdigest()
    return packet, proposal


def characterization_fixture():
    packet, proposal = fixture()
    popular, unique, wallet = packet['selectors']
    unique_selectors = []
    for index in range(32):
        selector = deepcopy(unique)
        selector.update(id='unique-key-' + str(index), path='/listings/page?limit=1&asOf=1234&q=independent-unique-' + str(index))
        unique_selectors.append(selector)
    packet['selectors'] = [popular, *unique_selectors, wallet]
    rows = [('warmup', 1, 15, 1, 'shared-feed'), ('popular', 700, 715, 1, 'shared-feed'),
            ('unique', 32, 47, 32, 'unique-feeds'), ('private-authorization', 25, 40, 1, 'shared-feed'),
            ('private-cookie', 25, 40, 1, 'shared-feed'), ('wallet', 25, 40, 1, 'wallet')]
    definition = {'purpose': 'sustained-low-rate-characterization', 'cachePolicySha256': SHA,
                  'marketTtlSeconds': 5, 'perRequestSeconds': 15,
                  'phases': [{'kind': kind, 'requests': count, 'maxSeconds': seconds, 'distinctKeys': distinct, 'keyGroup': group}
                             for kind, count, seconds, distinct, group in rows]}
    packet['characterization'] = definition
    packet['phases'] = [{'kind': kind, 'requests': count, 'maxSeconds': seconds,
                         'selectors': [wallet['id']] if kind == 'wallet' else [item['id'] for item in unique_selectors] if kind == 'unique' else [popular['id']]}
                        for kind, count, seconds, _, _ in rows]
    packet['limits'].update(maxRequests=1000, concurrency=1, requestsPerSecond='1', perRequestSeconds=15, trafficSeconds=900)
    packet['window']['expiresAt'] = driver.utc(NOW + timedelta(seconds=3590))
    packet['api']['concurrency'] = 1
    proposal['input']['proposal']['apiConcurrency'] = 1
    proposal['input']['workload'].update(maxConcurrency=1, trafficSeconds=900, totalSeconds=3600,
                                         requestsPerSecond='1', distinctKeys=64, characterization=deepcopy(definition))
    proposal['input']['funding']['expiresAt'] = packet['window']['expiresAt']
    packet['proposalSHA256'] = hashlib.sha256(driver.canonical(proposal)).hexdigest()
    return packet, proposal


def characterization_result(packet):
    # Synthetic metadata only: no 15-minute traffic, transport or native evidence.
    phases = []; at = NOW
    for phase in packet['phases']:
        end = at + timedelta(seconds=phase['maxSeconds'])
        phases.append({'kind': phase['kind'], 'startedAt': driver.utc(at), 'endedAt': driver.utc(end),
                       'planned': phase['requests'], 'attempted': phase['requests'], 'valid': phase['requests'],
                       'statusCounts': {'200': phase['requests']}, 'errors': {}, 'responseBytes': phase['requests'] * 100,
                       'distinctSelectors': len(phase['selectors']), 'p50Microseconds': 100000,
                       'p95Microseconds': 500000 if phase['kind'] == 'popular' else 200000,
                       'cachedOnlyP95Microseconds': None, 'uncachedOnlyP95Microseconds': None,
                       'popularCacheHitMillionths': None})
        at = end
    return {'schemaVersion': 1, 'kind': 'PrivateLaunchReadTraffic', 'runId': packet['runId'], 'packetSHA256': SHA,
            'driverSHA256': packet['driverSHA256'], 'targetFingerprint': driver.fingerprint(
                {'api': packet['api'], 'sql': packet['sql'], 'route': packet['route'], 'releaseRevision': packet['releaseRevision']}),
            'startedAt': driver.utc(NOW), 'completedAt': driver.utc(at), 'phases': phases,
            'attempted': sum(phase['requests'] for phase in packet['phases']), 'trafficComplete': True, 'failureCategory': None,
            'cacheAttribution': 'unknown', 'qualificationPassed': False, 'nativeIdentityOrApprovalVerifiedByDriver': False,
            'tokenSignatureVerifiedByDriver': False, 'providerCallsOrSQLMutation': False, 'controllerPublication': None,
            'cutoverAuthorized': False}


def body(selector):
    rows = deepcopy(selector['expected']['rows'])
    for item in rows:
        if item['chain'] is None: del item['chain']
    expected = selector['expected']
    value = rows if selector['path'].startswith('/wallet/') else {'items': rows, 'asOf': expected['asOf'], 'hasMore': expected['hasMore'], 'nextCursor': expected['nextCursor']}
    return driver.canonical(value)


class GoodTransport:
    def __init__(self, runner):
        self.runner = runner; self.calls = []; self.active = 0; self.peak = 0; self.lock = threading.Lock()
    def get(self, path, kind, until):
        with self.lock:
            self.calls.append((path, kind, time.monotonic())); self.active += 1; self.peak = max(self.peak, self.active)
        try:
            selector = next(value for value in self.runner.selected.values() if value['path'] == path)
            return 200, {'cache-control': 'no-store' if kind in ('private-authorization', 'private-cookie', 'wallet') else 'public, max-age=0, s-maxage=5, must-revalidate'}, body(selector)
        finally:
            with self.lock: self.active -= 1


def execute(directory, packet=None, factory=GoodTransport):
    packet, proposal = fixture(datetime.now(timezone.utc)) if packet is None else packet
    selected = driver.validate(packet, datetime.now(timezone.utc), proposal, executing=True)
    runner = driver.Runner(packet, SHA, selected, 'SYNTHETIC-NOT-A-VALID-IAM-TOKEN', time.time() + 60, Path(directory), transport_factory=factory)
    return runner, runner.run(), packet


def counters(result, packet, popular_hits=None):
    phases = []; total = {key: 0 for key in driver.COUNTERS}
    for phase in result['phases']:
        before = {'observedAt': phase['startedAt'], 'resetID': SHA, **total}
        kind = phase['kind']; total = total.copy()
        if kind == 'popular':
            hits = phase['attempted'] if popular_hits is None else popular_hits
            total['hits'] += hits; total['misses'] += phase['attempted'] - hits
        else:
            total['bypasses' if kind in ('wallet', 'private-cookie', 'private-authorization') else 'misses'] += phase['attempted']
        after = {'observedAt': phase['endedAt'], 'resetID': SHA, **total}
        phases.append({'kind': kind, 'startedAt': phase['startedAt'], 'endedAt': phase['endedAt'], 'allInstancesCovered': True, 'noOtherTraffic': True,
                       'boundaryReviewSHA256': SHA, 'instances': [{'revision': packet['api']['revision'], 'revisionUID': packet['api']['revisionUID'], 'instanceID': 'synthetic-instance', 'before': before, 'after': after}]})
    return {'runSHA256': SHA, 'packetSHA256': SHA, 'reviewSHA256': SHA, 'phases': phases}


class ContractTests(unittest.TestCase):
    def refuse(self, mutation):
        packet, proposal = fixture(); mutation(packet, proposal)
        with self.assertRaises((driver.Refused, ValueError, TypeError, KeyError)):
            driver.validate(packet, NOW, proposal)

    def test_complete_contract_is_not_authority(self):
        packet, proposal = fixture(); selected = driver.validate(packet, NOW, proposal)
        self.assertEqual(len(selected), 3)
        self.assertEqual(list(driver.KINDS), [phase['kind'] for phase in packet['phases']])

    def test_exact_native_target_and_immutable_release(self):
        for mutation in [lambda p, _: p['api'].update(uri='https://aggro-run-api-other.run.app'), lambda p, _: p['api'].update(uid=UID),
                         lambda p, _: p['api'].update(image='api:latest'), lambda p, _: p['api'].update(revision=driver.API + '/revisions/other'),
                         lambda p, _: p['sql'].update(createTime='2026-10-24T16:24:17.039Z'), lambda p, _: p['sql'].update(maxConnections=200),
                         lambda p, _: p['route'].update(vip='8.8.8.8'), lambda p, _: p['route'].update(serviceAccountEmail='other@example.invalid'),
                         lambda p, _: p.update(driverSHA256='f' * 64), lambda p, _: p['api'].update(poolSize=3)]:
            self.refuse(mutation)

    def test_missing_unknown_or_stale_proofs_refused(self):
        for mutation in [lambda p, _: p['approvals'].update(funding=None), lambda p, _: p['api'].update(evidenceSHA256=None),
                         lambda p, _: p['api'].update(observedAt='2026-10-24T00:00:00Z'), lambda p, _: p['sql'].update(databaseOID=None),
                         lambda p, _: p['route'].update(observedAt='2026-10-25T10:01:00Z'), lambda p, _: p.update(credentials='SENSITIVE')]:
            self.refuse(mutation)

    def test_parent_proposal_limits_are_not_defaults_or_eligibility(self):
        for mutation in [lambda p, q: q['input']['workload'].update(maxRequests=None), lambda p, q: q['input']['proposal'].update(apiConcurrency=None),
                         lambda p, q: q['input']['workload'].update(maxRequests=1), lambda p, q: q['input']['workload'].update(maxConcurrency=0),
                         lambda p, q: q['input']['workload'].update(requestsPerSecond='1'), lambda p, q: q['input']['workload'].update(totalSeconds=10),
                         lambda p, q: q['input']['workload'].update(distinctKeys=1), lambda p, q: q['input']['funding'].update(maximumExperimentUsd='0.1'),
                         lambda p, q: q['input']['release'].update(revision='f' * 40), lambda p, q: p['approvals'].update(maximumExperimentUsd='451')]:
            self.refuse(mutation)

    def test_scheduling_and_absolute_cleanup_budget(self):
        for mutation in [lambda p, _: p['limits'].update(maxRequests=5), lambda p, _: p['limits'].update(concurrency=3),
                         lambda p, _: p['limits'].update(trafficSeconds=1), lambda p, _: p['limits'].update(cleanupReserveSeconds=101),
                         lambda p, _: p['phases'][0].update(requests=1000000), lambda p, _: p['window'].update(expiresAt='2026-10-26T10:00:00Z')]:
            self.refuse(mutation)
        p, q = fixture(); p['window']['startsAt'] = '2026-10-25T10:00:01Z'
        with self.assertRaises(driver.Refused): driver.validate(p, NOW, q, executing=True)

    def test_low_rate_cannot_reset_pacing_at_every_phase(self):
        packet, proposal = fixture()
        packet['limits'].update(requestsPerSecond='0.1', trafficSeconds=6)
        for phase in packet['phases']:
            phase['maxSeconds'] = 1
        with self.assertRaisesRegex(driver.Refused, 'phase-budget-impossible'):
            driver.validate(packet, NOW, proposal)

    def test_unused_earlier_phase_budget_cannot_fund_a_short_later_phase(self):
        packet, proposal = fixture()
        packet['limits'].update(requestsPerSecond='0.1', trafficSeconds=60)
        for phase in packet['phases']:
            phase['maxSeconds'] = 11
        packet['phases'][0]['maxSeconds'] = 40
        packet['phases'][-1]['maxSeconds'] = 1
        # The full window exceeds the global 51-second dispatch/drain minimum;
        # the final phase still cannot wait out its inherited 10-second interval.
        packet['limits']['trafficSeconds'] = 100
        proposal['input']['workload']['trafficSeconds'] = 100
        with self.assertRaisesRegex(driver.Refused, 'phase-budget-impossible'):
            driver.validate(packet, NOW, proposal)

    def test_repeated_later_phase_reserves_the_inherited_interval(self):
        packet, proposal = fixture()
        packet['limits'].update(requestsPerSecond='0.1', trafficSeconds=60)
        for phase in packet['phases']:
            phase['maxSeconds'] = 11
        packet['phases'][0]['maxSeconds'] = 1
        packet['phases'][1].update(requests=2, maxSeconds=11)
        with self.assertRaisesRegex(driver.Refused, 'phase-budget-impossible'):
            driver.validate(packet, NOW, proposal)

    def test_first_phase_can_dispatch_immediately_and_later_bounds_can_fit(self):
        packet, proposal = fixture()
        packet['limits'].update(requestsPerSecond='0.1', trafficSeconds=60)
        for phase in packet['phases']:
            phase['maxSeconds'] = 11
        packet['phases'][0]['maxSeconds'] = 1
        selected = driver.validate(packet, NOW, proposal)
        self.assertEqual(set(selected), {item['id'] for item in packet['selectors']})
        # Additional requests in a later phase need their own paced intervals.
        packet['phases'][1].update(requests=2, maxSeconds=21)
        packet['limits']['trafficSeconds'] = 70
        proposal['input']['workload']['trafficSeconds'] = 70
        driver.validate(packet, NOW, proposal)

    def test_route_allowlist_excludes_providers_and_mutations(self):
        for path in ['https://example.invalid/listings/page', '//example.invalid/listings/page', '/chain/context', '/transactions/prepare', '/config', '/wallet/cardano/holdings', '/listings/page?limit=1&asOf=1234&nonce=1', '/listings/page?limit=1&asOf=1234&limit=2', '/listings/page?limit=1&asOf=1234&q=%0a', '/listings/page?limit=1&asOf=1234&q=%XX', '/wallet/cardano/listings?address=addr1qqqqqqqqqqqqqqqqqqqq&paymentAddresses=x']:
            with self.subTest(path=path):
                with self.assertRaises((driver.Refused, ValueError)): driver.checked_path(path)

    def test_unique_keys_cannot_be_nonce_aliases_or_pre_warmed(self):
        self.refuse(lambda p, _: p['selectors'][1].update(path=p['selectors'][0]['path']))
        self.refuse(lambda p, _: p['selectors'][1].update(path='/listings/page?asOf=1234&q=independent-a&limit=1'))
        self.refuse(lambda p, _: p['selectors'][1].update(path='/listings/page?asOf=1234&q=INDEPENDENT-A&limit=1&chain=cardano&from=0&to=1234'))
        self.refuse(lambda p, _: p['phases'][2].update(requests=2))
        self.refuse(lambda p, _: p['phases'][1].update(selectors=['unique-key']))

    def test_selector_nonempty_ordered_precise_simple_economics(self):
        for mutation in [lambda p, _: p['selectors'][0]['expected'].update(rows=[]), lambda p, _: p['selectors'][0]['expected']['rows'][0].update(priceLovelace=9007199254740993),
                         lambda p, _: p['selectors'][0]['expected']['rows'][0].update(priceLovelace='0'), lambda p, _: p['selectors'][0]['expected']['rows'][0]['asset'].update(unit='0' * 58),
                         lambda p, _: p['selectors'][0]['expected'].update(hasMore=1), lambda p, _: p['selectors'][0]['expected'].update(nextCursor='unexpected')]:
            self.refuse(mutation)

    def test_semantic_validator_rejects_decoys_precision_asset_owner_and_drift(self):
        packet, _ = fixture(); selector = packet['selectors'][0]
        good = json.loads(body(selector)); driver.validate_body(body(selector), selector)
        for mutate in [lambda v: v['items'][0].update(id='wrong'), lambda v: v['items'][0].update(priceLovelace=9007199254740993),
                       lambda v: v['items'][0].update(seller='other'), lambda v: v['items'][0].update(venue='jpg-v2'),
                       lambda v: v['items'][0]['asset'].update(quantity='2'), lambda v: v['items'][0]['utxo'].update(index=True),
                       lambda v: v['items'][0].update(nativePrice=None), lambda v: v['items'][0].update(priceScope='order'),
                       lambda v: v['items'][0].update(priceScope='asset'), lambda v: v['items'][0].update(recoveryOnly=False),
                       lambda v: v['items'][0].update(auction=None), lambda v: v['items'][0].update(projectionId='other-order'),
                       lambda v: v['items'][0].update(cnftClose=None), lambda v: v.update(hasMore=0), lambda v: v.update(items=[])]:
            changed = deepcopy(good); mutate(changed)
            with self.assertRaises(driver.Refused): driver.validate_body(driver.canonical(changed), selector)
        raw = body(selector).replace(b'"hasMore":false', b'"hasMore":false,"hasMore":false')
        with self.assertRaises(driver.Refused): driver.validate_body(raw, selector)


    def test_explicit_simple_asset_markers_match_exactly(self):
        packet, proposal = fixture(); selector = packet['selectors'][0]
        selector['expected']['rows'][0].update(priceScope='asset', recoveryOnly=False)
        driver.validate(packet, NOW, proposal); driver.validate_body(body(selector), selector)
        raw = json.loads(body(selector)); del raw['items'][0]['priceScope']
        with self.assertRaises(driver.Refused): driver.validate_body(driver.canonical(raw), selector)
        self.refuse(lambda p, _: p['selectors'][0]['expected']['rows'][0].update(priceScope='order'))
        self.refuse(lambda p, _: p['selectors'][0]['expected']['rows'][0].update(recoveryOnly=True))


class CharacterizationContractTests(unittest.TestCase):
    def refuse(self, mutation):
        packet, proposal = characterization_fixture(); mutation(packet, proposal)
        with self.assertRaises(driver.Refused): driver.validate(packet, NOW, proposal)

    def test_selected_definition_binds_exact_phases_and_34_semantic_keys(self):
        packet, proposal = characterization_fixture()
        self.assertEqual(len(driver.validate(packet, NOW, proposal)), 34)
        self.assertEqual(sum(phase['requests'] for phase in packet['phases']), 808)
        self.assertEqual(sum(phase['maxSeconds'] for phase in packet['phases']), 897)

    def test_selection_must_match_parent_and_cannot_be_silently_dropped(self):
        mutations = [lambda p, q: p.pop('characterization'),
                     lambda p, q: q['input']['workload'].pop('characterization'),
                     lambda p, q: p['characterization'].update(cachePolicySha256='b' * 64),
                     lambda p, q: q['input']['workload'].update(characterization=None)]
        for mutation in mutations: self.refuse(mutation)

    def test_selected_policy_and_exact_definition_types_are_required(self):
        for value in (None, 'A' * 64, 'not-a-policy-hash'):
            self.refuse(lambda p, q: (p['characterization'].update(cachePolicySha256=value),
                                      q['input']['workload']['characterization'].update(cachePolicySha256=value)))
        for mutation in [lambda p, q: p['characterization'].update(purpose='sustained-acceptance'),
                         lambda p, q: p['characterization'].update(marketTtlSeconds=True),
                         lambda p, q: p['characterization']['phases'][0].update(distinctKeys=True),
                         lambda p, q: p['characterization'].update(extra='unsupported')]:
            self.refuse(mutation)

    def test_selected_envelope_and_phase_allocation_cannot_drift(self):
        mutations = [lambda p, q: p['limits'].update(requestsPerSecond='2'),
                     lambda p, q: p['limits'].update(concurrency=2),
                     lambda p, q: p['limits'].update(perRequestSeconds=14),
                     lambda p, q: p['phases'][1].update(requests=699),
                     lambda p, q: p['phases'][1].update(maxSeconds=716),
                     lambda p, q: q['input']['workload'].update(maxConcurrency=2)]
        for mutation in mutations: self.refuse(mutation)

    def test_private_groups_reuse_the_exact_shared_semantic_key(self):
        self.refuse(lambda p, q: p['phases'][4].update(selectors=['unique-key-0']))
        def alias(p, q):
            selector = deepcopy(p['selectors'][0]); selector['id'] = 'shared-alias'
            p['selectors'].append(selector); p['phases'][4]['selectors'] = ['shared-alias']
        self.refuse(alias)

    def test_absent_and_null_selection_remain_legacy_compatible(self):
        for explicit_null in (False, True):
            packet, proposal = fixture()
            if explicit_null:
                packet['characterization'] = None
                proposal['input']['workload']['characterization'] = None
            self.assertEqual(len(driver.validate(packet, NOW, proposal)), 3)


class ExecutionTests(unittest.TestCase):
    def test_all_phases_accounted_and_cache_never_inferred(self):
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            runner, result, packet = execute(directory)
            self.assertTrue(result['trafficComplete']); self.assertEqual(result['attempted'], 6)
            self.assertEqual(len(runner.transport.calls), 6); self.assertLessEqual(runner.transport.peak, packet['limits']['concurrency'])
            self.assertFalse(result['qualificationPassed']); self.assertFalse(result['nativeIdentityOrApprovalVerifiedByDriver'])
            self.assertIsNone(runner.token)
            for phase in result['phases']:
                self.assertIsNone(phase['cachedOnlyP95Microseconds']); self.assertIsNone(phase['popularCacheHitMillionths'])
            driver.validate_result(packet, SHA, result)
            self.assertEqual(stat.S_IMODE((Path(directory) / 'result.json').stat().st_mode), 0o600)

    def test_status_errors_count_and_never_retry(self):
        for code in (301, 401, 403, 429, 500):
            class Status(GoodTransport):
                def get(self, path, kind, until):
                    self.calls.append((path, kind, time.monotonic())); return code, {}, b'SENSITIVE-ERROR-BODY'
            with self.subTest(code=code), tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
                runner, result, _ = execute(directory, factory=Status)
                self.assertFalse(result['trafficComplete']); self.assertEqual(len(runner.transport.calls), 1)
                self.assertEqual(result['phases'][0]['statusCounts'], {str(code): 1})
                self.assertEqual(result['phases'][0]['errors'], {'http-status': 1})
                self.assertNotIn('SENSITIVE', (Path(directory) / 'result.json').read_text())

    def test_unknown_exception_never_logs_token_or_response(self):
        class Bad(GoodTransport):
            def get(self, *args): raise OSError('SENSITIVE-TOKEN-AND-URL')
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            _, result, _ = execute(directory, factory=Bad)
            self.assertEqual(result['phases'][0]['errors'], {'transport-or-response-error': 1})
            self.assertNotIn('SENSITIVE', (Path(directory) / 'result.json').read_text())

    def test_private_wallet_no_store_and_body_bounds_enforced(self):
        for change in ('cache', 'body', 'row'):
            class Bad(GoodTransport):
                def get(self, path, kind, until):
                    status, headers, raw = super().get(path, kind, until)
                    if change == 'cache' and kind == 'private-authorization': headers['cache-control'] = 'public'
                    if change == 'body': raw = b'x' * (driver.MAX_BODY + 1)
                    if change == 'row': raw = b'{"items":[]}'
                    return status, headers, raw
            with self.subTest(change=change), tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
                _, result, _ = execute(directory, factory=Bad)
                self.assertFalse(result['trafficComplete'])

    def test_interruption_closes_active_socket_and_stops_dispatch(self):
        closed = threading.Event()
        class FakeSocket:
            def shutdown(self, how): closed.set()
            def close(self): closed.set()
        class Interrupted(GoodTransport):
            def get(self, *args):
                self.calls.append(args); sock = FakeSocket(); self.runner.register(sock, self.runner.until)
                self.runner.stop('interrupted'); self.runner.unregister(sock)
                raise OSError('ignored')
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            runner, result, _ = execute(directory, factory=Interrupted)
            self.assertTrue(closed.is_set()); self.assertEqual(result['failureCategory'], 'interrupted')
            self.assertEqual(len(runner.transport.calls), 1)

    def test_token_expiry_and_wall_deadline_stop_dispatch(self):
        for cause in ('token', 'wall', 'monotonic'):
            class Expired(GoodTransport):
                def get(self, path, kind, until):
                    value = super().get(path, kind, until)
                    if cause == 'token': self.runner.expiry = 0
                    if cause == 'wall': self.runner.packet['window']['expiresAt'] = driver.utc(datetime.now(timezone.utc))
                    if cause == 'monotonic': self.runner.until = 0
                    return value
            with self.subTest(cause=cause), tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
                runner, result, _ = execute(directory, factory=Expired)
                self.assertFalse(result['trafficComplete']); self.assertEqual(len(runner.transport.calls), 1)

    def test_actual_main_thread_signals_do_not_lock_or_deadlock_shutdown(self):
        packet, proposal = fixture(datetime.now(timezone.utc))
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            runner = driver.Runner(packet, SHA, driver.validate(packet, datetime.now(timezone.utc), proposal), 'synthetic', time.time() + 60, Path(directory), transport_factory=GoodTransport)
            old = {}
            try:
                for signum in (signal.SIGINT, signal.SIGTERM):
                    old[signum] = signal.signal(signum, lambda *_: runner.request_interruption())
                with runner.lock:
                    os.kill(os.getpid(), signal.SIGINT)
                    os.kill(os.getpid(), signal.SIGTERM)
                    self.assertTrue(runner.interrupted)
                class ShutdownSignal:
                    def shutdown(self, how): os.kill(os.getpid(), signal.SIGTERM)
                    def close(self): os.kill(os.getpid(), signal.SIGINT)
                runner.sockets[ShutdownSignal()] = runner.until
                runner.stop('interrupted')
                self.assertTrue(runner.stopped.is_set()); self.assertEqual(runner.failure, 'interrupted')
            finally:
                for signum, handler in old.items(): signal.signal(signum, handler)

    def test_monotonic_token_expiry_cannot_be_extended_by_wall_clock(self):
        class Expired(GoodTransport):
            def get(self, path, kind, until):
                value = super().get(path, kind, until)
                self.runner.token_until = self.runner.clock.mono() - 1
                self.runner.expiry = time.time() + 100000
                return value
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            _, result, _ = execute(directory, factory=Expired)
            self.assertFalse(result['trafficComplete']); self.assertEqual(result['failureCategory'], 'token-expired')

    def test_global_rate_has_no_catchup_burst_or_phase_reset(self):
        class Delayed(GoodTransport):
            def get(self, path, kind, until):
                value = super().get(path, kind, until)
                if len(self.calls) == 1: time.sleep(.04)
                return value
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            packet, proposal = fixture(datetime.now(timezone.utc)); packet['limits']['requestsPerSecond'] = '100'
            packet['phases'][0]['requests'] = 4
            runner, result, _ = execute(directory, (packet, proposal), Delayed)
            times = [entry[2] for entry in runner.transport.calls]
            self.assertTrue(result['trafficComplete'])
            self.assertTrue(all(b - a >= .008 for a, b in zip(times, times[1:])))


class CacheTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix='nft273-test-')
        _, self.result, self.packet = execute(self.temporary.name)
        self.evidence = counters(self.result, self.packet)
    def tearDown(self): self.temporary.cleanup()
    def assess(self, evidence=None, result=None):
        return driver.assess_cache(self.packet, SHA, self.result if result is None else result, self.evidence if evidence is None else evidence, SHA)

    def test_counter_assessment_separate_honest_and_never_qualifies(self):
        result = self.assess()
        self.assertTrue(any('workload definition unknown' in gap for gap in result['gaps']))
        self.assertFalse(result['httpCriteriaEstablishedBySuppliedReviewedEvidence'])
        self.assertFalse(result['characterizationComplete']); self.assertFalse(result['sustainedPopularAcceptanceEstablished'])
        self.assertFalse(result['qualificationPassed']); self.assertFalse(result['nativeProvenanceVerifiedByDriver'])
        popular = result['phases'][1]
        self.assertEqual(popular['cacheHitMillionths'], 1000000)
        self.assertEqual(popular['popularAttemptedDenominator'], 1)
        self.assertIsNotNone(popular['cachedOnlyP95Microseconds'])

    def test_legacy_collapsed_summary_remains_compatible_and_unknown(self):
        at = self.result['startedAt']
        self.result['completedAt'] = at
        for phase in self.result['phases']:
            phase['startedAt'] = phase['endedAt'] = at
        result = self.assess(counters(self.result, self.packet))
        self.assertFalse(result['characterizationComplete'])
        self.assertFalse(result['sustainedPopularAcceptanceEstablished'])
        self.assertTrue(any('workload definition unknown' in gap for gap in result['characterizationGaps']))

    def test_missing_phase_or_boundary_remains_unknown(self):
        for mutate in [lambda e: e.update(phases=[]), lambda e: e['phases'][1].update(noOtherTraffic=False),
                       lambda e: e['phases'][1].update(allInstancesCovered=False), lambda e: e['phases'][1].update(startedAt=driver.utc(NOW))]:
            changed = deepcopy(self.evidence); mutate(changed)
            result = self.assess(changed)
            self.assertTrue(result['gaps']); self.assertFalse(result['httpCriteriaEstablishedBySuppliedReviewedEvidence'])
            self.assertIsNone(result['phases'][1]['cacheHitMillionths'])

    def test_revision_instance_reset_decrease_denominator_and_reused_window(self):
        mutations = [lambda e: e['phases'][1]['instances'][0].update(revisionUID='wrong'),
                     lambda e: e['phases'][1]['instances'].append(deepcopy(e['phases'][1]['instances'][0])),
                     lambda e: e['phases'][1]['instances'][0]['after'].update(resetID='f' * 64),
                     lambda e: e['phases'][1]['instances'][0]['after'].update(hits=100),
                     lambda e: e['phases'][1]['instances'][0]['after'].update(misses=0),
                     lambda e: e['phases'][2]['instances'][0]['before'].update(observedAt=e['phases'][0]['startedAt'])]
        for mutate in mutations:
            changed = deepcopy(self.evidence); mutate(changed)
            self.assertTrue(self.assess(changed)['gaps'])

    def test_coalesced_is_not_a_hit_and_mixed_latency_not_cached(self):
        changed = deepcopy(self.evidence)
        changed['phases'][1]['instances'][0]['after'].update(hits=0, coalesced=1)
        result = self.assess(changed)
        self.assertEqual(result['phases'][1]['cacheHitMillionths'], 0)
        self.assertIsNone(result['phases'][1]['cachedOnlyP95Microseconds'])

    def test_result_hash_and_counts_cannot_be_relabelled(self):
        changed = deepcopy(self.evidence); changed['runSHA256'] = 'f' * 64
        with self.assertRaises(driver.Refused): self.assess(changed)
        for mutate in [lambda r: r.update(qualificationPassed=True), lambda r: r['phases'][1].update(planned=100),
                       lambda r: r['phases'].append(deepcopy(r['phases'][1])), lambda r: r['phases'][1].update(valid=True)]:
            result = deepcopy(self.result); mutate(result)
            with self.assertRaises(driver.Refused): self.assess(result=result)


class CharacterizationCacheTests(unittest.TestCase):
    def setUp(self):
        self.packet, self.proposal = characterization_fixture()
        driver.validate(self.packet, NOW, self.proposal)
        self.result = characterization_result(self.packet)

    def assess(self, hits=560, evidence=None):
        supplied = counters(self.result, self.packet, popular_hits=hits) if evidence is None else evidence
        return driver.assess_cache(self.packet, SHA, self.result, supplied, SHA)

    def retime(self, durations, phase_gap=timedelta(0), cleanup_tail=timedelta(0)):
        at = NOW
        self.assertEqual(len(durations), len(self.result['phases']))
        for index, (phase, duration) in enumerate(zip(self.result['phases'], durations)):
            if index: at += phase_gap
            phase['startedAt'] = driver.utc(at); at += duration; phase['endedAt'] = driver.utc(at)
            if not duration:
                phase['p50Microseconds'] = phase['p95Microseconds'] = 0 if phase['attempted'] else None
        self.result['startedAt'] = driver.utc(NOW)
        self.result['completedAt'] = driver.utc(at + cleanup_tail)

    def test_complete_80_to_83_percent_is_characterization_not_acceptance(self):
        for hits in (560, 583):
            result = self.assess(hits)
            self.assertTrue(result['characterizationComplete']); self.assertEqual(result['characterizationGaps'], [])
            self.assertFalse(result['sustainedPopularAcceptanceEstablished'])
            self.assertFalse(result['httpCriteriaEstablishedBySuppliedReviewedEvidence'])
            self.assertFalse(result['qualificationPassed']); self.assertFalse(result['nativeProvenanceVerifiedByDriver'])
            popular = result['phases'][1]
            self.assertEqual(popular['popularHitNumerator'], hits)
            self.assertEqual(popular['popularAttemptedDenominator'], 700)
            self.assertEqual(popular['popularValidRequests'], 700)
            self.assertEqual(popular['cacheHitMillionths'], hits * 1000000 // 700)
            self.assertEqual(popular['reviewedCounterDeltas'], {'hits': hits, 'misses': 700 - hits, 'coalesced': 0, 'bypasses': 0, 'rejected': 0})
            self.assertEqual(popular['allAttemptP95Microseconds'], 500000)
            self.assertIsNone(popular['cachedOnlyP95Microseconds'])
            self.assertEqual(result['phases'][2]['uncachedOnlyP95Microseconds'], 200000)
            self.assertTrue(any('popular cache hit target' in gap for gap in result['gaps']))

    def test_even_all_hit_characterization_keeps_sustained_acceptance_open(self):
        result = self.assess(700)
        self.assertTrue(result['characterizationComplete'])
        self.assertEqual(result['phases'][1]['cacheHitMillionths'], 1000000)
        self.assertEqual(result['phases'][1]['cachedOnlyP95Microseconds'], 500000)
        self.assertFalse(result['sustainedPopularAcceptanceEstablished'])
        self.assertFalse(result['httpCriteriaEstablishedBySuppliedReviewedEvidence'])

    def test_missing_counters_preserve_unknown_metrics_and_incomplete_characterization(self):
        evidence = counters(self.result, self.packet, popular_hits=560)
        evidence['phases'] = [phase for phase in evidence['phases'] if phase['kind'] != 'popular']
        result = self.assess(evidence=evidence)
        self.assertFalse(result['characterizationComplete'])
        popular = result['phases'][1]
        self.assertEqual(popular['attempted'], 700); self.assertEqual(popular['valid'], 700)
        self.assertEqual(popular['allAttemptP95Microseconds'], 500000)
        for field in ('reviewedCounterDeltas', 'popularHitNumerator', 'popularAttemptedDenominator',
                      'popularValidRequests', 'cacheHitMillionths', 'cachedOnlyP95Microseconds'):
            self.assertIsNone(popular[field])
        self.assertTrue(result['characterizationGaps'])

    def test_tiny_selected_phase_is_refused_instead_of_relabelled(self):
        self.packet['phases'][1]['requests'] = 1
        self.result = characterization_result(self.packet)
        with self.assertRaises(driver.Refused): self.assess(1)

    def test_rejected_counter_cannot_describe_an_all_valid200_phase(self):
        evidence = counters(self.result, self.packet, popular_hits=560)
        # Replace the warmup miss with a rejection while preserving every later
        # cumulative counter boundary and each phase's total denominator.
        for phase in evidence['phases']:
            for side in ('before', 'after'):
                sample = phase['instances'][0][side]
                if sample['misses']:
                    sample['misses'] -= 1; sample['rejected'] += 1
        result = self.assess(evidence=evidence)
        self.assertFalse(result['characterizationComplete'])
        self.assertTrue(result['characterizationGaps'])
        self.assertEqual(result['phases'][0]['status'], 'unknown')
        self.assertIsNone(result['phases'][0]['reviewedCounterDeltas'])

    def test_collapsed_selected_traffic_cannot_complete_characterization(self):
        self.retime([timedelta(0)] * 6)
        with self.assertRaisesRegex(driver.Refused, 'selected-phase-duration-impossible'):
            self.assess()

    def test_selected_popular_duration_uses_exact_microsecond_boundary(self):
        durations = [timedelta(seconds=phase['maxSeconds']) for phase in self.packet['phases']]
        durations[1] = timedelta(seconds=699)
        self.retime(durations)
        self.assertTrue(self.assess()['characterizationComplete'])
        durations[1] -= timedelta(microseconds=1)
        self.retime(durations)
        with self.assertRaisesRegex(driver.Refused, 'selected-phase-duration-impossible'):
            self.assess()

    def test_selected_aggregate_pacing_cannot_reset_or_use_cleanup_padding(self):
        durations = [timedelta(seconds=phase['requests'] - 1) for phase in self.packet['phases']]
        self.retime(durations)
        with self.assertRaisesRegex(driver.Refused, 'selected-total-duration-impossible'):
            self.assess()
        self.retime(durations, cleanup_tail=timedelta(seconds=5))
        with self.assertRaisesRegex(driver.Refused, 'selected-traffic-duration-impossible'):
            self.assess()

    def test_selected_aggregate_exact_boundary_with_phase_gaps_can_fit(self):
        durations = [timedelta(seconds=phase['requests'] - 1) for phase in self.packet['phases']]
        self.retime(durations, phase_gap=timedelta(seconds=1))
        self.assertEqual(driver.stamp(self.result['completedAt']) - NOW, timedelta(seconds=807))
        self.assertTrue(self.assess()['characterizationComplete'])

    def test_zero_and_one_partial_attempts_preserve_zero_duration_raw_receipts(self):
        for attempts in (0, 1):
            self.result = characterization_result(self.packet)
            self.result['phases'] = self.result['phases'][:1]
            phase = self.result['phases'][0]
            phase.update(attempted=attempts, valid=attempts, statusCounts={'200': attempts} if attempts else {},
                         responseBytes=attempts * 100)
            self.result.update(attempted=attempts, trafficComplete=False, failureCategory='interrupted')
            self.retime([timedelta(0)])
            driver.validate_result(self.packet, SHA, self.result)
            self.assertFalse(self.assess()['characterizationComplete'])

    def test_partial_duration_uses_attempted_instead_of_planned_count(self):
        self.result['phases'] = self.result['phases'][:2]
        self.result['phases'][1].update(attempted=3, valid=2, statusCounts={'200': 2, '0': 1},
                                        errors={'interrupted': 1}, responseBytes=200)
        self.result.update(attempted=4, trafficComplete=False, failureCategory='interrupted')
        self.retime([timedelta(0), timedelta(seconds=2)], phase_gap=timedelta(seconds=1))
        driver.validate_result(self.packet, SHA, self.result)
        self.assertFalse(self.assess(2)['characterizationComplete'])
        self.retime([timedelta(0), timedelta(seconds=2, microseconds=-1)], phase_gap=timedelta(seconds=1))
        with self.assertRaisesRegex(driver.Refused, 'selected-phase-duration-impossible'):
            driver.validate_result(self.packet, SHA, self.result)

    def test_phase_budget_overrun_is_a_gap_without_discarding_raw_result(self):
        durations = [timedelta(seconds=phase['maxSeconds']) for phase in self.packet['phases']]
        durations[1] += timedelta(seconds=1)
        self.retime(durations)
        driver.validate_result(self.packet, SHA, self.result)
        assessed = self.assess()
        self.assertFalse(assessed['characterizationComplete'])
        self.assertTrue(any('phase budget' in gap for gap in assessed['characterizationGaps']))

    def test_aggregate_budget_overrun_is_a_characterization_gap(self):
        durations = [timedelta(seconds=phase['maxSeconds']) for phase in self.packet['phases']]
        self.retime(durations, phase_gap=timedelta(seconds=1))
        driver.validate_result(self.packet, SHA, self.result)
        assessed = self.assess()
        self.assertFalse(assessed['characterizationComplete'])
        self.assertTrue(any('aggregate time budget' in gap for gap in assessed['characterizationGaps']))

    def test_initial_delay_consumes_the_aggregate_budget_but_cleanup_tail_does_not(self):
        for prefix, cleanup, complete in (
            (timedelta(seconds=1000), timedelta(0), False),
            (timedelta(seconds=3), timedelta(0), True),
            (timedelta(seconds=3, microseconds=1), timedelta(0), False),
            (timedelta(seconds=3), timedelta(seconds=5), True),
        ):
            self.result = characterization_result(self.packet)
            for phase in self.result['phases']:
                for field in ('startedAt', 'endedAt'):
                    phase[field] = driver.utc(driver.stamp(phase[field]) + prefix)
            self.result['completedAt'] = driver.utc(driver.stamp(self.result['phases'][-1]['endedAt']) + cleanup)
            driver.validate_result(self.packet, SHA, self.result)
            assessed = self.assess()
            self.assertEqual(assessed['characterizationComplete'], complete)
            self.assertEqual(any('from result start' in gap for gap in assessed['characterizationGaps']), not complete)
            self.assertFalse(assessed['httpCriteriaEstablishedBySuppliedReviewedEvidence'])
            self.assertFalse(assessed['qualificationPassed'])

    def test_cleanup_boundary_and_result_cleanup_tail_are_distinct(self):
        durations = [timedelta(seconds=phase['maxSeconds']) for phase in self.packet['phases']]
        self.retime(durations, cleanup_tail=timedelta(seconds=5))
        self.assertTrue(self.assess()['characterizationComplete'])
        self.packet['window']['expiresAt'] = driver.utc(NOW + timedelta(seconds=899))
        self.result['completedAt'] = self.result['phases'][-1]['endedAt']
        driver.validate(self.packet, NOW, self.proposal)
        assessed = self.assess()
        self.assertFalse(assessed['characterizationComplete'])
        self.assertTrue(any('absolute cleanup boundary' in gap for gap in assessed['characterizationGaps']))

    def test_selected_offline_assessment_binds_raw_files_without_traffic(self):
        with tempfile.TemporaryDirectory(prefix='nft275-test-') as directory:
            root = Path(directory)
            packet_path = root / 'packet.json'; packet_path.write_bytes(driver.canonical(self.packet))
            packet_sha = hashlib.sha256(packet_path.read_bytes()).hexdigest()
            self.result['packetSHA256'] = packet_sha
            run_path = root / 'result.json'; run_path.write_bytes(driver.canonical(self.result))
            run_sha = hashlib.sha256(run_path.read_bytes()).hexdigest()
            evidence = counters(self.result, self.packet, popular_hits=560)
            evidence.update(packetSHA256=packet_sha, runSHA256=run_sha)
            counter_path = root / 'counters.json'; counter_path.write_bytes(driver.canonical(evidence))
            counter_sha = hashlib.sha256(counter_path.read_bytes()).hexdigest()
            parent_path = root / 'proposal.json'; parent_path.write_bytes(driver.canonical(self.proposal))
            args = ['--packet', str(packet_path), '--packet-sha256', packet_sha, '--proposal', str(parent_path),
                    '--out', str(root / 'assessment'), '--assess-cache', str(counter_path), '--counters-sha256', counter_sha,
                    '--result', str(run_path), '--result-sha256', run_sha]
            with patch.object(driver, 'token_from_fd', side_effect=AssertionError('credential read forbidden')), patch.object(driver.socket, 'socket', side_effect=AssertionError('network forbidden')):
                self.assertEqual(driver.main(args), 2)
            assessment = json.loads((root / 'assessment/assessment.json').read_bytes())
            self.assertTrue(assessment['characterizationComplete'])
            self.assertEqual(assessment['phases'][1]['cacheHitMillionths'], 800000)
            self.assertFalse(assessment['httpCriteriaEstablishedBySuppliedReviewedEvidence'])


class CredentialTransportCLITests(unittest.TestCase):
    def jwt(self, **overrides):
        claims = {'aud': driver.API_URI, 'email': driver.GSA, 'email_verified': True, 'iss': 'https://accounts.google.com',
                  'iat': int(NOW.timestamp()) - 10, 'exp': int(NOW.timestamp()) + 60, **overrides}
        encode = lambda value: base64.urlsafe_b64encode(driver.canonical(value)).rstrip(b'=')
        return encode({'alg': 'RS256'}) + b'.' + encode(claims) + b'.synthetic'

    def test_secure_fake_token_fd_only_and_unverified_claims(self):
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            path = Path(directory) / 'synthetic-token'; path.write_bytes(self.jwt()); path.chmod(0o600)
            descriptor = os.open(path, os.O_RDONLY)
            try:
                token, expiry = driver.token_from_fd(descriptor, driver.API_URI, NOW)
                self.assertEqual(token.encode(), self.jwt()); self.assertGreater(expiry, NOW.timestamp())
            finally: os.close(descriptor)
            for token in [self.jwt(aud='https://other.invalid'), self.jwt(exp=int(NOW.timestamp())), self.jwt() + b'\n', self.jwt(email='other@example.invalid')]:
                path.write_bytes(token); descriptor = os.open(path, os.O_RDONLY)
                try:
                    with self.assertRaises(driver.Refused): driver.token_from_fd(descriptor, driver.API_URI, NOW)
                finally: os.close(descriptor)
            path.chmod(0o644); descriptor = os.open(path, os.O_RDONLY)
            try:
                with self.assertRaises(driver.Refused): driver.token_from_fd(descriptor, driver.API_URI, NOW)
            finally: os.close(descriptor)

    def test_pipe_and_writable_fd_refused_without_read_or_block(self):
        read_fd, write_fd = os.pipe()
        try:
            with patch.object(driver.os, 'pread', side_effect=AssertionError('must not read pipe')):
                with self.assertRaises(driver.Refused): driver.token_from_fd(read_fd, driver.API_URI, NOW)
        finally: os.close(read_fd); os.close(write_fd)
        with tempfile.TemporaryFile() as token:
            os.fchmod(token.fileno(), 0o600); token.write(self.jwt()); token.flush()
            with self.assertRaises(driver.Refused): driver.token_from_fd(token.fileno(), driver.API_URI, NOW)

    def test_transport_headers_no_redirect_retry_or_body(self):
        calls = []
        class Response:
            status = 302
        class Connection:
            def __init__(self, *args): pass
            def request(self, method, path, body, headers): calls.append((method, path, body, headers))
            def getresponse(self): return Response()
            def close(self): pass
        packet, proposal = fixture(datetime.now(timezone.utc))
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            selected = driver.validate(packet, datetime.now(timezone.utc), proposal)
            runner = driver.Runner(packet, SHA, selected, 'synthetic-token', time.time() + 60, Path(directory))
            with patch.object(driver, 'PinnedConnection', Connection):
                for kind in driver.KINDS:
                    self.assertEqual(runner.transport.get(packet['selectors'][0]['path'], kind, runner.until), (302, {}, b''))
        for method, _, payload, headers in calls:
            self.assertEqual(method, 'GET'); self.assertIsNone(payload)
            self.assertEqual(headers['X-Serverless-Authorization'], 'Bearer synthetic-token')
        self.assertNotIn('Authorization', calls[0][3]); self.assertNotIn('Cookie', calls[0][3])
        self.assertIn('Authorization', calls[3][3]); self.assertIn('Cookie', calls[4][3])

    def test_tls_uses_literal_vip_verified_native_hostname_and_registered_handshake(self):
        events = []
        class Sock:
            def settimeout(self, value): pass
            def connect(self, destination): events.append(('connect', destination))
            def do_handshake(self): events.append(('handshake',))
        raw, wrapped = Sock(), Sock()
        with patch.dict(os.environ, {}, clear=True):
            context = ssl.create_default_context()
        self.assertTrue(context.check_hostname); self.assertEqual(context.verify_mode, ssl.CERT_REQUIRED)
        class Context:
            minimum_version = None
            verify_mode = ssl.CERT_REQUIRED
            check_hostname = True
            post_handshake_auth = False
            def wrap_socket(self, sock, **kwargs): events.append(('wrap', kwargs)); return wrapped
        with patch.object(driver.ssl, 'create_default_context', return_value=Context()), patch.object(driver.socket, 'socket', return_value=raw), patch.object(driver.socket, 'getaddrinfo', side_effect=AssertionError('DNS forbidden')):
            connection = driver.PinnedConnection('aggro-run-api-5xpkb3ia5q-uc.a.run.app', '199.36.153.8', 1, lambda sock: events.append(('register', sock)))
            connection.connect()
        self.assertIn(('connect', ('199.36.153.8', 443)), events)
        self.assertIn(('wrap', {'server_hostname': 'aggro-run-api-5xpkb3ia5q-uc.a.run.app', 'do_handshake_on_connect': False}), events)
        self.assertLess(events.index(('register', wrapped)), events.index(('handshake',)))

    def test_execute_keylog_setting_refused_before_input_output_or_credentials(self):
        for value in ('', '/synthetic/SENSITIVE-KEYLOG-DESTINATION'):
            with self.subTest(value=bool(value)), tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
                root = Path(directory)
                args = ['--execute', '--packet', 'unused', '--packet-sha256', SHA, '--proposal', 'unused', '--out', str(root / 'out'), '--token-fd', '3']
                error = io.StringIO()
                with patch.dict(os.environ, {'SSLKEYLOGFILE': value}), patch.object(driver, 'read_regular', side_effect=AssertionError('input read forbidden')) as read, patch.object(driver, 'token_from_fd', side_effect=AssertionError('credential read forbidden')) as token, patch.object(driver.ssl, 'create_default_context', side_effect=AssertionError('TLS factory forbidden')) as factory, contextlib.redirect_stderr(error):
                    self.assertEqual(driver.main(args), 1)
                read.assert_not_called(); token.assert_not_called(); factory.assert_not_called()
                self.assertFalse((root / 'out').exists()); self.assertNotIn('SENSITIVE', error.getvalue())

    def test_direct_credential_reader_keylog_setting_refused_before_fd_access(self):
        with patch.dict(os.environ, {'SSLKEYLOGFILE': ''}), patch.object(driver.os, 'fstat', side_effect=AssertionError('FD access forbidden')) as info:
            with self.assertRaises(driver.Refused): driver.token_from_fd(3, driver.API_URI, NOW)
        info.assert_not_called()

    def test_tls_factory_keylog_guard_and_context_verification_fail_closed(self):
        for value in ('', '/synthetic/SENSITIVE-KEYLOG-DESTINATION'):
            with patch.dict(os.environ, {'SSLKEYLOGFILE': value}), patch.object(driver.ssl, 'create_default_context', side_effect=AssertionError('factory must not run')) as factory:
                with self.assertRaises(driver.Refused): driver.PinnedConnection('synthetic', '199.36.153.8', 1, lambda _: None)
            factory.assert_not_called()
        class Context:
            minimum_version = None
            verify_mode = ssl.CERT_REQUIRED
            check_hostname = True
            post_handshake_auth = False
            keylog_filename = None
        for field, value in [('keylog_filename', '/synthetic/SENSITIVE-KEYLOG-DESTINATION'), ('check_hostname', False), ('verify_mode', ssl.CERT_NONE)]:
            context = Context(); setattr(context, field, value)
            with self.subTest(field=field), patch.dict(os.environ, {}, clear=True), patch.object(driver.ssl, 'create_default_context', return_value=context), patch.object(driver.socket, 'socket', side_effect=AssertionError('network forbidden')) as network:
                with self.assertRaises(driver.Refused): driver.PinnedConnection('synthetic', '199.36.153.8', 1, lambda _: None)
            network.assert_not_called()
        with patch.dict(os.environ, {}, clear=True), patch.object(driver.ssl, 'create_default_context', return_value=Context()):
            connection = driver.PinnedConnection('synthetic', '199.36.153.8', 1, lambda _: None)
            self.assertIsNone(connection._context.keylog_filename)
            self.assertTrue(connection._context.check_hostname)
            self.assertEqual(connection._context.verify_mode, ssl.CERT_REQUIRED)
            connection._context.keylog_filename = '/synthetic/SENSITIVE-KEYLOG-DESTINATION'
            with patch.object(driver.socket, 'socket', side_effect=AssertionError('network forbidden')) as network:
                with self.assertRaises(driver.Refused): connection.connect()
            network.assert_not_called()

    def test_transport_rechecks_keylog_environment_before_connection(self):
        packet, proposal = fixture(datetime.now(timezone.utc))
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            selected = driver.validate(packet, datetime.now(timezone.utc), proposal)
            runner = driver.Runner(packet, SHA, selected, 'synthetic-token', time.time() + 60, Path(directory))
            with patch.dict(os.environ, {'SSLKEYLOGFILE': '/synthetic/SENSITIVE-KEYLOG-DESTINATION'}), patch.object(driver, 'PinnedConnection', side_effect=AssertionError('connection forbidden')) as connection:
                with self.assertRaises(driver.Refused): runner.transport.get(packet['selectors'][0]['path'], 'popular', runner.until)
            connection.assert_not_called()

    def test_header_budget_refuses_large_or_trickled_header_bytes(self):
        reader = driver.HeaderReader(io.BytesIO(b'a' * (driver.MAX_HEADERS + 1) + b'\n'))
        with self.assertRaises(driver.Refused): reader.readline()

    def test_slow_header_drip_is_shutdown_at_absolute_request_deadline(self):
        # AF_UNIX socketpair, injected HTTP connection: no DNS/TLS/native network.
        class DripConnection(driver.http.client.HTTPConnection):
            response_class = driver.BoundedResponse
            def __init__(self, hostname, vip, timeout, active):
                super().__init__('synthetic-local', timeout=timeout); self.active = active
            def connect(self):
                client, server = socket.socketpair(); self.sock = client; self.active(client)
                def drip():
                    try:
                        server.recv(8192)
                        for byte in b'HTTP/1.1 200 OK\r\nX-Slow: ' + b'x' * 1000:
                            server.send(bytes([byte])); time.sleep(.01)
                    except OSError: pass
                    finally: server.close()
                threading.Thread(target=drip, daemon=True).start()
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory, patch.object(driver, 'PinnedConnection', DripConnection):
            started = time.monotonic(); _, result, _ = execute(directory, factory=driver.PrivateTransport)
            self.assertFalse(result['trafficComplete']); self.assertLess(time.monotonic() - started, 2.5)
            self.assertEqual(result['attempted'], 1)

    def test_slow_body_drip_is_shutdown_and_known_status_retained(self):
        class DripConnection(driver.http.client.HTTPConnection):
            response_class = driver.BoundedResponse
            def __init__(self, hostname, vip, timeout, active):
                super().__init__('synthetic-local', timeout=timeout); self.active = active
            def connect(self):
                client, server = socket.socketpair(); self.sock = client; self.active(client)
                def drip():
                    try:
                        server.recv(8192)
                        server.sendall(b'HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 50000\r\n\r\n')
                        for _ in range(5000): server.send(b'x'); time.sleep(.01)
                    except OSError: pass
                    finally: server.close()
                threading.Thread(target=drip, daemon=True).start()
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory, patch.object(driver, 'PinnedConnection', DripConnection):
            started = time.monotonic(); _, result, _ = execute(directory, factory=driver.PrivateTransport)
            self.assertFalse(result['trafficComplete']); self.assertLess(time.monotonic() - started, 2.5)
            self.assertEqual(result['phases'][0]['statusCounts'], {'200': 1})
            self.assertGreater(result['phases'][0]['responseBytes'], 0)

    def test_exclusive_journal_directory_fsync_failure_precedes_credentials(self):
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            root = Path(directory); packet, proposal = fixture(datetime.now(timezone.utc))
            source = root / 'packet.json'; source.write_bytes(driver.canonical(packet)); parent = root / 'proposal.json'; parent.write_bytes(driver.canonical(proposal))
            args = ['--execute', '--packet', str(source), '--packet-sha256', hashlib.sha256(source.read_bytes()).hexdigest(), '--proposal', str(parent), '--out', str(root / 'out'), '--token-fd', '3']
            actual = os.fsync; calls = []
            def fail_directory(fd):
                calls.append(stat.S_ISDIR(os.fstat(fd).st_mode))
                if calls[-1]: raise OSError('injected')
                return actual(fd)
            with contextlib.redirect_stderr(io.StringIO()), patch.object(driver.os, 'fsync', side_effect=fail_directory), patch.object(driver, 'token_from_fd', side_effect=AssertionError('credential read forbidden')):
                self.assertEqual(driver.main(args), 1)
            self.assertEqual(calls, [False, True]); self.assertTrue((root / 'out/attempt.json').exists())

    def test_default_cli_never_reads_token_or_opens_transport_and_sanitizes_arguments(self):
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            root = Path(directory); packet, proposal = fixture(datetime.now(timezone.utc))
            source = root / 'packet.json'; source.write_bytes(driver.canonical(packet)); digest = hashlib.sha256(source.read_bytes()).hexdigest()
            parent = root / 'proposal.json'; parent.write_bytes(driver.canonical(proposal))
            args = ['--packet', str(source), '--packet-sha256', digest, '--proposal', str(parent), '--out', str(root / 'out')]
            with patch.object(driver, 'token_from_fd', side_effect=AssertionError('credential read forbidden')), patch.object(driver.socket, 'socket', side_effect=AssertionError('network forbidden')):
                self.assertEqual(driver.main(args), 0)
            result = json.loads((root / 'out/validation.json').read_bytes())
            self.assertFalse(result['qualificationPassed']); self.assertEqual(result['execution'], 'not-performed')
            stderr = io.StringIO()
            with contextlib.redirect_stderr(stderr): self.assertEqual(driver.main(['--unexpected', 'SENSITIVE-ARGV']), 1)
            self.assertNotIn('SENSITIVE', stderr.getvalue())

    def test_execute_cli_journals_before_fake_credential_and_never_qualifies(self):
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            root = Path(directory); packet, proposal = fixture(datetime.now(timezone.utc))
            source = root / 'packet.json'; source.write_bytes(driver.canonical(packet)); parent = root / 'proposal.json'; parent.write_bytes(driver.canonical(proposal))
            credential = root / 'synthetic-only-token'; credential.write_bytes(self.jwt()); credential.chmod(0o600)
            descriptor = os.open(credential, os.O_RDONLY)
            args = ['--execute', '--packet', str(source), '--packet-sha256', hashlib.sha256(source.read_bytes()).hexdigest(), '--proposal', str(parent), '--out', str(root / 'out'), '--token-fd', str(descriptor)]
            def fake_token(fd, uri, now):
                self.assertTrue((root / 'out/attempt.json').exists())
                return 'SYNTHETIC-SECRET-SENTINEL', time.time() + 60
            real_runner = driver.Runner
            def factory(*args): return real_runner(*args, transport_factory=GoodTransport)
            with patch.object(driver, 'token_from_fd', side_effect=fake_token), patch.object(driver, 'Runner', side_effect=factory):
                self.assertEqual(driver.main(args), 2)
            with self.assertRaises(OSError): os.fstat(descriptor)
            for path in (root / 'out').iterdir(): self.assertNotIn('SYNTHETIC-SECRET', path.read_text())
            result = json.loads((root / 'out/result.json').read_bytes())
            self.assertTrue(result['trafficComplete']); self.assertFalse(result['qualificationPassed'])

    def test_historical_offline_assessment_requires_no_fresh_token_or_target(self):
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            root = Path(directory); traffic = root / 'traffic'; traffic.mkdir()
            _, result, packet = execute(traffic)
            _, proposal = fixture(datetime.now(timezone.utc))
            ago = lambda value: driver.utc(driver.stamp(value) - timedelta(days=2))
            for field in ('api', 'sql', 'route'): packet[field]['observedAt'] = ago(packet[field]['observedAt'])
            for field in ('startsAt', 'expiresAt'): packet['window'][field] = ago(packet['window'][field])
            proposal['input']['funding']['expiresAt'] = packet['window']['expiresAt']
            packet['proposalSHA256'] = hashlib.sha256(driver.canonical(proposal)).hexdigest()
            for field in ('startedAt', 'completedAt'): result[field] = ago(result[field])
            for phase in result['phases']:
                for field in ('startedAt', 'endedAt'): phase[field] = ago(phase[field])
            packet_path = root / 'packet.json'; packet_path.write_bytes(driver.canonical(packet))
            packet_sha = hashlib.sha256(packet_path.read_bytes()).hexdigest(); result['packetSHA256'] = packet_sha
            result['targetFingerprint'] = driver.fingerprint({'api': packet['api'], 'sql': packet['sql'], 'route': packet['route'], 'releaseRevision': packet['releaseRevision']})
            run_path = root / 'result.json'; run_path.write_bytes(driver.canonical(result)); run_sha = hashlib.sha256(run_path.read_bytes()).hexdigest()
            evidence = counters(result, packet); evidence.update(packetSHA256=packet_sha, runSHA256=run_sha)
            counter_path = root / 'counters.json'; counter_path.write_bytes(driver.canonical(evidence)); counter_sha = hashlib.sha256(counter_path.read_bytes()).hexdigest()
            parent_path = root / 'proposal.json'; parent_path.write_bytes(driver.canonical(proposal))
            args = ['--packet', str(packet_path), '--packet-sha256', packet_sha, '--proposal', str(parent_path), '--out', str(root / 'assessment'), '--assess-cache', str(counter_path), '--counters-sha256', counter_sha, '--result', str(run_path), '--result-sha256', run_sha]
            with patch.object(driver, 'token_from_fd', side_effect=AssertionError('credential read forbidden')), patch.object(driver.socket, 'socket', side_effect=AssertionError('network forbidden')):
                self.assertEqual(driver.main(args), 2)
            assessment = json.loads((root / 'assessment/assessment.json').read_bytes())
            self.assertFalse(assessment['qualificationPassed']); self.assertFalse(assessment['characterizationComplete'])
            self.assertFalse(assessment['sustainedPopularAcceptanceEstablished'])

    def test_packet_hash_refused_before_credential_or_transport(self):
        with tempfile.TemporaryDirectory(prefix='nft273-test-') as directory:
            root = Path(directory); packet, proposal = fixture(datetime.now(timezone.utc))
            source = root / 'packet.json'; source.write_bytes(driver.canonical(packet)); parent = root / 'proposal.json'; parent.write_bytes(driver.canonical(proposal))
            with contextlib.redirect_stderr(io.StringIO()), patch.object(driver, 'token_from_fd', side_effect=AssertionError('credential read forbidden')), patch.object(driver.socket, 'socket', side_effect=AssertionError('network forbidden')):
                code = driver.main(['--execute', '--packet', str(source), '--packet-sha256', '0' * 64, '--proposal', str(parent), '--out', str(root / 'out'), '--token-fd', '3'])
            self.assertEqual(code, 1); self.assertFalse((root / 'out').exists())


if __name__ == '__main__': unittest.main()

"""Focused launcher lifecycle tests. Every subprocess is mocked; no Docker runs."""
from contextlib import redirect_stdout, redirect_stderr
import importlib.util
import hashlib
import io
import json
import os
import re
from pathlib import Path
import signal
import socket
import stat
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('local_load_rehearsal', Path(__file__).with_name('rehearse-load.py'))
launcher = importlib.util.module_from_spec(spec)
spec.loader.exec_module(launcher)


class LauncherTests(unittest.TestCase):
    def receipts(self, fixture):
        large = fixture != 'smoke'
        limits = {'totalSeconds': 205 if fixture == 'mixed' else 175 if large else 85,
                  'httpSeconds': 90 if fixture == 'mixed' else 60 if large else 30,
                  'requests': 512 if fixture == 'mixed' else 320 if large else 160,
                  'concurrency': 2, 'requestBodyBytes': 4096,
                  'responseBodyBytes': 262144, 'perRequestMs': 3000, 'queueJobs': 8}
        counts = {'first-origin-request': 1, 'popular-warmup': 4, 'popular-cacheable': 64,
                  'unique-cacheable': 32, 'private-cache-bypass': 16, 'wallet-specific': 8, 'venue-mix': 16}
        if large:
            counts.update({'deep-cursor': 32, 'sparse-tail': 32, 'policy-selectors': 32})
        if fixture == 'mixed':
            counts.update({'collections-catalog': 24, 'assets-and-desks': 32,
                           'sales-history': 32, 'activity-history': 32,
                           'indexing-retry-freshness': 40})
        smoke = {'schemaVersion': 1, 'kind': 'local-sql-api-load-smoke', 'fixtureName': fixture,
                 'localExecutionPassed': True, 'targetProfilesQualified': False, 'limits': limits,
                 'originalClaimGuardsTested': True, 'economicInvariantsUnchanged': True,
                 'queue': {'enqueued': 8, 'pendingDuplicatesRejected': 8, 'completed': 8},
                 'phases': [{'name': name, 'plannedRequests': n, 'attemptedRequests': n,
                             'transportOrValidationErrors': 0, 'statusCounts': {'200': n}} for name, n in counts.items()],
                 'dataset': {'plannedSyntheticListings': 4096 if large else 64,
                             'plannedPolicies': 64 if large else 4, 'plannedWallets': 64 if large else 2,
                             'observedSyntheticListings': 4096 if large else 64,
                             'observedPolicies': 64 if large else 4, 'observedWallets': 64 if large else 2,
                             'maxWalletListings': 64 if large else 32,
                             'dominantPolicyRows': 3686 if fixture == 'skewed' else 64 if large else 16,
                             'observedVenues': ({'aggro': 3686, 'jpg-v2': 137, 'jpg-v3': 137, 'cnftio': 136}
                                                if fixture == 'skewed' else
                                                {v: 1024 if large else 16 for v in ('aggro', 'jpg-v2', 'jpg-v3', 'cnftio')})}}
        if fixture == 'mixed':
            smoke['mixed'] = {
                'dataset': {'collections': 64, 'assets': 4096, 'sales': 128, 'activity': 256},
                'archive': {'records': 8, 'probes': 16, 'coldReads': 13, 'unavailableRejected': 1,
                            'objectRanges': 14, 'corruptionRejected': True, 'repairedReadPassed': True,
                            'networkMismatchRejected': True, 'originalBytesPreserved': True},
                'indexing': {'jobs': 8, 'completed': 8, 'firstAttempt': 1, 'retryAttempt': 2,
                             'retryFailures': 1, 'effectsObserved': 8, 'duplicateCallbacksFenced': 8,
                             'freshRows': 8, 'notBeforeDeadline': True, 'failurePersisted': True,
                             'initialReadPassed': True, 'freshReadPassed': True,
                             'ownedRowsRestored': True, 'originalRowsUnchanged': True,
                             'retryAt': '2026-10-28T04:00:30.000001Z',
                             'claimedRetryAt': '2026-10-28T04:00:30.000001001Z'}}
            labels = ['listings-page', 'wallet-listings', 'collections', 'collection',
                      'collection-desk', 'asset', 'sales-page', 'activity-page']
            routes, queries = [], []
            for i, label in enumerate(labels):
                n, free = (390, 300) if i == 0 else (1, 0)
                routes.append({'route': label, 'handlerRequests': n, 'completedRequests': n,
                               'requestsWithSql': n - free, 'sqlFreeRequests': free})
            for i, label in enumerate(labels + ['pool-identity']):
                n = 90 if i == 0 else 1
                queries.append({'route': label, 'sqlSha256': format(i + 1, '064x'), 'count': n,
                                'errors': 0, 'commandTagRowsAffectedKnownSubtotal': n,
                                'missingCommandTags': 0, 'p50Ms': 1, 'p95Ms': 1,
                                'maxMs': 1, 'totalMs': n})
            smoke['actualApiSqlProfile'] = {
                'scope': ('point-in-time local aggro_api pool trace accounting; SHA256 of exact SQL, no SQL text/arguments/errors; '
                          'pgx Query/QueryRow/Exec lifecycle client elapsed through completion or row consumption, '
                          'including network, excluding pool acquisition; not server execution time or SQL wait '
                          'attribution; SQL-free requests are not cache-hit proof; internal pool-identity '
                          'queries are separate from handler SQL; key/event/sample limits bound recorded evidence, '
                          'not query execution'),
                'instrumented': True, 'complete': True,
                'limits': {'distinctKeys': 64, 'queryEvents': 4096, 'requests': 4096, 'sqlBytes': 65536},
                'handlerRequests': 397, 'completedRequests': 397, 'requestsWithSql': 97,
                'sqlFreeRequests': 300, 'inFlightRequests': 0, 'queryStarts': 98, 'queryEvents': 98,
                'queryErrors': 0, 'inFlightQueries': 0, 'poolIdentityQueries': 1,
                'routes': routes, 'queries': queries}
        evidence = {'schemaVersion': 1, 'kind': 'local-profile-evidence-map', 'localFixtureName': fixture,
                    'localSmokeExecuted': True, 'controllerPublication': None,
                    'profiles': [{'profile': {'workers': workers, 'tier': tier},
                                  'automaticSelectionAllowed': False, 'status': 'unqualified',
                                  'qualifiedAt': None, 'targetFingerprint': None}
                                 for workers in (1, 2)
                                 for tier in ('db-custom-1-3840', 'db-custom-2-8192', 'db-custom-4-16384')],
                    'plan': {'targetExecutionAuthorized': False, 'localSmokeLimits': dict(limits),
                             'futureWorkloads': [{'id': 'future-plan', 'executed': False}]}}
        return smoke, evidence

    def run_case(self, failure=None, *, endpoint=None, env=None, port='127.0.0.1:55197',
                 postgres='postgres (PostgreSQL) 16.13', existing_out=False, use_path_go=False,
                 tcp_startup=False, fixture=None):
        selected = fixture or 'smoke'
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        base = Path(temporary.name).resolve()
        sock = socket.socket(socket.AF_UNIX)
        sock.bind(str(base / 'docker.sock'))
        self.addCleanup(sock.close)
        endpoint = endpoint or 'unix://' + str(base / 'docker.sock')
        out = base / 'evidence'
        if existing_out:
            out.mkdir()
            (out / 'keep').write_text('prior evidence')
        state = {'objects': {}, 'removed': [], 'calls': [], 'smoke': False, 'out': out,
                 'tcp_ready': False, 'tcp_checks': 0, 'unix_checks': 0}
        cid = 'b' * 64
        clock = [0.0]

        def completed(args, code=0, stdout=b'', stderr=b''):
            return subprocess.CompletedProcess(args, code, stdout, stderr)

        def fake(args, **kwargs):
            state['calls'].append((args, kwargs))
            if args[0] != 'docker':
                if args[-1] == 'version':
                    return completed(args, stdout=b'go version go1.27.3 darwin/arm64\n')
                if 'build' in args:
                    if failure == 'build':
                        return completed(args, 1, stderr=b'private build configuration: SENTINEL_SECRET')
                    Path(args[args.index('-o') + 1]).write_bytes(b'local-binary-fixture')
                    return completed(args)
                self.assertEqual(args[1:], ['-mode', 'smoke', '-fixture', selected, '-out', str(out)])
                state['smoke'] = True
                if tcp_startup and not state['tcp_ready']:
                    return completed(args, 1, stderr=b'bootstrap TCP listener is not ready')
                if failure in ('signal', 'signal-int'):
                    signal.raise_signal(signal.SIGTERM if failure == 'signal' else signal.SIGINT)
                if failure == 'deadline':
                    clock[0] = launcher.TTL_SECONDS + 1
                if failure == 'smoke':
                    return completed(args, 2, stdout=b'private response body: SENTINEL_SECRET',
                                     stderr=b'postgresql://secret@cloud/private SENTINEL_SECRET')
                smoke, evidence = self.receipts(selected)
                if failure == 'unsafe-smoke':
                    smoke['targetProfilesQualified'] = True
                smoke_bytes = (json.dumps(smoke) + '\n').encode()
                evidence['localSmokeReceiptSha256'] = hashlib.sha256(smoke_bytes).hexdigest()
                if failure == 'unsafe-profile':
                    evidence['profiles'][0]['automaticSelectionAllowed'] = True
                if failure == 'unsafe-publication':
                    evidence['controllerPublication'] = {'receipt': 'SENTINEL_SECRET'}
                if failure == 'missing-profile-gate':
                    evidence['profiles'][0].pop('qualifiedAt')
                if failure == 'mismatched-sha':
                    evidence['localSmokeReceiptSha256'] = 'c' * 64
                if failure == 'executed-future':
                    evidence['plan']['futureWorkloads'][0]['executed'] = True
                if failure == 'plan-only':
                    evidence['localSmokeExecuted'] = False
                    evidence['localSmokeReceiptSha256'] = None
                for name, raw in (('smoke.json', smoke_bytes),
                                  ('profile-evidence.json', (json.dumps(evidence) + '\n').encode())):
                    path = out / name
                    with path.open('xb') as handle:
                        handle.write(raw)
                    os.chmod(path, 0o600)
                if failure == 'public-artifact':
                    os.chmod(out / 'smoke.json', 0o644)
                return completed(args)
            a = args[3:] if args[:2] == ['docker', '--host'] else args[1:]
            if a[:2] == ['context', 'show']:
                return completed(args, stdout=b'desktop-linux\n')
            if a[:2] == ['context', 'inspect']:
                return completed(args, stdout=json.dumps(endpoint).encode())
            if a[:2] == ['image', 'inspect']:
                return completed(args, stdout=('sha256:' + 'a' * 64).encode())
            if a[0] == 'run':
                journal = json.loads((out / 'create-smoke.json').read_text())
                self.assertEqual(journal['name'], a[a.index('--name') + 1])
                self.assertIsNone(journal['confirmedID'])
                self.assertEqual(stat.S_IMODE((out / 'create-smoke.json').stat().st_mode), 0o600)
                self.assertFalse(state['objects'], 'only one fresh container may be created')
                labels = {}
                for index, arg in enumerate(a):
                    if arg == '--label':
                        key, value = a[index + 1].split('=', 1)
                        labels[key] = value
                if failure != 'lost-absent':
                    state['objects'][cid] = {'Id': cid, 'Name': '/' + journal['name'], 'Image': 'sha256:' + 'a' * 64,
                        'Config': {'Labels': labels}, 'Mounts': [],
                        'HostConfig': {'NetworkMode': 'default', 'Privileged': False,
                            'Memory': 536870912, 'MemorySwap': 536870912, 'NanoCpus': 1000000000,
                            'PidsLimit': 128, 'Tmpfs': {'/var/lib/postgresql/data': 'rw,size=384m'},
                            'RestartPolicy': {'Name': 'no'}, 'AutoRemove': True},
                        'NetworkSettings': {'Ports': {'5432/tcp': [{'HostIp': '127.0.0.1', 'HostPort': port.rsplit(':', 1)[-1]}]}}}
                    if failure == 'resource-unbounded':
                        state['objects'][cid]['HostConfig']['Memory'] = 0
                    if failure == 'wrong-image':
                        state['objects'][cid]['Image'] = 'sha256:' + 'c' * 64
                    drift = {'swap-unbounded': ('MemorySwap', -1), 'cpu-unbounded': ('NanoCpus', 0),
                             'pids-unbounded': ('PidsLimit', 0), 'privileged': ('Privileged', True),
                             'host-network': ('NetworkMode', 'host'), 'host-mount': ('Binds', ['/:/host:rw']),
                             'added-capability': ('CapAdd', ['SYS_ADMIN']), 'wrong-tmpfs': ('Tmpfs', {}),
                             'restart': ('RestartPolicy', {'Name': 'always'})}
                    if failure in drift:
                        key, value = drift[failure]
                        state['objects'][cid]['HostConfig'][key] = value
                    if failure == 'extra-volume':
                        state['objects'][cid]['Mounts'] = [{'Type': 'volume', 'Destination': '/extra'}]
                    if failure == 'public-binding':
                        state['objects'][cid]['NetworkSettings']['Ports']['5432/tcp'][0]['HostIp'] = '0.0.0.0'
                    if failure == 'binding-mismatch':
                        state['objects'][cid]['NetworkSettings']['Ports']['5432/tcp'][0]['HostPort'] = '55222'
                if failure not in ('lost-name', 'lost-absent'):
                    Path(a[a.index('--cidfile') + 1]).write_text('c' * 64 if failure == 'cid-mismatch' else cid)
                if failure in ('lost-cid', 'lost-name', 'lost-absent'):
                    raise subprocess.TimeoutExpired(args, kwargs['timeout'], stderr=b'SENTINEL_SECRET')
                return completed(args, stdout=cid.encode())
            if a[0] == 'port':
                return completed(args, stdout=(port + '\n').encode())
            if a[0] == 'exec':
                if a[2] == 'pg_isready':
                    if '-h' not in a:
                        # The image's initialization server is socket-only.
                        state['unix_checks'] += 1
                        return completed(args)
                    self.assertEqual(a[a.index('-h') + 1], '127.0.0.1')
                    state['tcp_checks'] += 1
                    if tcp_startup and state['tcp_checks'] == 1:
                        return completed(args, 1)
                    state['tcp_ready'] = True
                    return completed(args)
                if a[-1] == '--version':
                    return completed(args, stdout=postgres.encode())
                return completed(args)
            if a[0] == 'inspect':
                candidate = a[-1]
                obj = state['objects'].get(candidate)
                if obj is None:
                    obj = next((obj for obj in state['objects'].values() if obj['Name'] == '/' + candidate), None)
                if obj is None:
                    return completed(args, 1, stderr=b'error: no such object: ' + candidate.encode())
                if state['smoke'] and failure == 'identity':
                    obj = {**obj, 'Name': '/someone-else'}
                if state['smoke'] and failure in ('labels-run', 'labels-kind'):
                    labels = dict(obj['Config']['Labels'])
                    labels.pop(launcher.RUN_LABEL if failure == 'labels-run' else launcher.KIND_LABEL)
                    obj = {**obj, 'Config': {'Labels': labels}}
                if a[a.index('--format') + 1] == '{{.Id}}':
                    return completed(args, stdout=obj['Id'].encode())
                return completed(args, stdout=json.dumps(obj).encode())
            if a[0] == 'rm':
                self.assertEqual(a[-1], cid)
                state['removed'].append(a[-1])
                if failure == 'cleanup':
                    return completed(args, 1, stderr=b'private daemon configuration: SENTINEL_SECRET')
                state['objects'].pop(a[-1])
                return completed(args)
            self.fail('unexpected subprocess: ' + repr(args))

        values = {'PATH': '/local/bin', 'HOME': '/local/home'}
        if not use_path_go:
            values['REHEARSAL_GO'] = '/local/pinned-go'
        values.update(env or {})
        output = io.StringIO()
        with patch.dict(os.environ, values, clear=True), patch.object(subprocess, 'run', side_effect=fake), \
                patch.object(launcher.shutil, 'which', return_value='/local/path-go'), \
                patch.object(launcher.time, 'monotonic', side_effect=lambda: clock[0]), \
                patch.object(launcher.time, 'sleep', side_effect=lambda seconds: clock.__setitem__(0, clock[0] + seconds)), \
                patch('sys.argv', ['rehearse-load', '--out', str(out)] + ([] if fixture is None else ['--fixture', fixture])), redirect_stdout(output):
            code = launcher.main()
        state['stdout'] = output.getvalue()
        report = json.loads((out / 'run.json').read_text()) if (out / 'run.json').exists() else None
        return code, report, state

    def test_large_named_fixtures_bind_work_and_bounds_without_arming_profiles(self):
        for fixture in ('volume', 'skewed', 'mixed'):
            with self.subTest(fixture=fixture):
                code, report, state = self.run_case(fixture=fixture)
                self.assertEqual(code, 0)
                self.assertEqual(report['fixtureName'], fixture)
                self.assertEqual(report['ttlSeconds'], 420 if fixture == 'mixed' else 390)
                self.assertEqual(report['executionLimitSeconds'], 210 if fixture == 'mixed' else 180)
                self.assertTrue(report['cleanup'][0]['removed'])
                calls = [kwargs for args, kwargs in state['calls'] if args[0] != 'docker' and '-mode' in args]
                self.assertEqual(calls[0]['timeout'], 210 if fixture == 'mixed' else 180)

    def test_selected_fixture_rejects_missing_or_contradictory_work_and_cardinality(self):
        import copy
        for fixture in ('smoke', 'volume', 'skewed', 'mixed'):
            smoke, evidence = self.receipts(fixture)
            def check(s, e):
                digest = hashlib.sha256(json.dumps(s).encode()).hexdigest()
                e['localSmokeReceiptSha256'] = digest
                launcher.validate_receipts(s, e, digest, fixture)
            check(smoke, evidence)
            for change in ('name', 'map-name', 'rows', 'nullable-observed', 'wallet-bound', 'skew', 'limit',
                           'bool-limit', 'missing-phase', 'duplicate-phase', 'short-attempts', 'bool-status',
                           'queue', 'claims', 'plan-limit', 'target-authorized'):
                s, e = copy.deepcopy(smoke), copy.deepcopy(evidence)
                if change == 'name':s['fixtureName'] = 'other'
                elif change == 'map-name':e['localFixtureName'] = 'other'
                elif change == 'rows':s['dataset']['observedSyntheticListings'] -= 1
                elif change == 'nullable-observed':s['dataset']['observedPolicies'] = None
                elif change == 'wallet-bound':s['dataset']['maxWalletListings'] += 1
                elif change == 'skew':s['dataset']['observedVenues']['aggro'] += 1
                elif change == 'limit':s['limits']['requests'] += 1
                elif change == 'bool-limit':s['limits']['concurrency'] = True
                elif change == 'missing-phase':s['phases'].pop()
                elif change == 'duplicate-phase':s['phases'][-1] = s['phases'][0]
                elif change == 'short-attempts':s['phases'][-1]['attemptedRequests'] -= 1
                elif change == 'bool-status':s['phases'][0]['statusCounts']['200'] = True
                elif change == 'queue':s['queue']['completed'] = 7
                elif change == 'claims':s['originalClaimGuardsTested'] = False
                elif change == 'plan-limit':e['plan']['localSmokeLimits']['requests'] += 1
                elif change == 'target-authorized':e['plan']['targetExecutionAuthorized'] = True
                with self.subTest(fixture=fixture, change=change), self.assertRaises(launcher.RehearsalFailure):
                    check(s, e)

    def test_mixed_profile_rejects_unmeasured_partial_or_leaking_query_evidence(self):
        import copy
        smoke, _ = self.receipts('mixed')
        good = smoke['actualApiSqlProfile']
        launcher.validate_api_sql_profile(good, 397)
        mutations = {
            'uninstrumented': lambda p: p.update(instrumented=False),
            'incomplete': lambda p: p.update(complete=False),
            'failure': lambda p: p.update(failureCode='overflow'),
            'missing-count': lambda p: p.pop('queryStarts'),
            'unpaired-start': lambda p: p.update(queryStarts=p['queryStarts'] + 1),
            'query-in-flight': lambda p: p.update(inFlightQueries=1),
            'request-in-flight': lambda p: p.update(inFlightRequests=1),
            'error': lambda p: p.update(queryErrors=1),
            'empty-identity': lambda p: p.update(poolIdentityQueries=0),
            'bool-counter': lambda p: p.update(queryEvents=True),
            'over-limit': lambda p: p['limits'].update(queryEvents=8192),
            'unknown-field': lambda p: p.update(sql='SENTINEL_PRIVATE_SQL'),
            'raw-route': lambda p: p['routes'][0].update(route='/wallet/SENTINEL_PRIVATE'),
            'duplicate-route': lambda p: p['routes'].append(p['routes'][0]),
            'route-counter': lambda p: p['routes'][0].update(completedRequests=0),
            'no-route-sql': lambda p: p['queries'].pop(1),
            'duplicate-query': lambda p: p['queries'].append(p['queries'][0]),
            'missing-query': lambda p: p['queries'][0].pop('count'),
            'unknown-query-field': lambda p: p['queries'][0].update(args=['SENTINEL_PRIVATE']),
            'missing-tag': lambda p: p['queries'][0].update(missingCommandTags=1),
            'unknown-row-count': lambda p: p['queries'][0].update(commandTagRowsAffectedKnownSubtotal=None),
            'query-error': lambda p: p['queries'][0].update(errors=1),
            'bad-hash': lambda p: p['queries'][0].update(sqlSha256='SENTINEL_PRIVATE'),
            'wrong-identity-route': lambda p: p['queries'][-1].update(route='listings-page'),
            'missing-duration': lambda p: p['queries'][0].update(p95Ms=None),
            'negative-duration': lambda p: p['queries'][0].update(p95Ms=-1),
            'nan-duration': lambda p: p['queries'][0].update(p95Ms=float('nan')),
            'infinite-duration': lambda p: p['queries'][0].update(p95Ms=float('inf')),
            'huge-duration': lambda p: p['queries'][0].update(totalMs=10 ** 1000),
            'reversed-duration': lambda p: p['queries'][0].update(p50Ms=2),
            'bool-duration': lambda p: p['queries'][0].update(p95Ms=True),
        }
        for name, mutate in mutations.items():
            value = copy.deepcopy(good)
            mutate(value)
            with self.subTest(name=name), self.assertRaises(launcher.RehearsalFailure) as error:
                launcher.validate_api_sql_profile(value, 397)
            self.assertNotIn('SENTINEL_PRIVATE', str(error.exception))

    def test_mixed_archive_retry_and_native_deadline_proof_cannot_be_omitted(self):
        import copy
        good, _ = self.receipts('mixed')
        launcher.validate_mixed_evidence(good, 397)
        mutations = {
            'missing-mixed': lambda s: s.pop('mixed'),
            'missing-profile': lambda s: s.pop('actualApiSqlProfile'),
            'null-catalog': lambda s: s['mixed']['dataset'].update(collections=None),
            'small-catalog': lambda s: s['mixed']['dataset'].update(assets=0),
            'bool-history': lambda s: s['mixed']['dataset'].update(sales=True),
            'missing-archive-range': lambda s: s['mixed']['archive'].pop('objectRanges'),
            'missing-archive-probe': lambda s: s['mixed']['archive'].update(probes=15),
            'corruption-unverified': lambda s: s['mixed']['archive'].update(corruptionRejected=False),
            'network-unverified': lambda s: s['mixed']['archive'].update(networkMismatchRejected=False),
            'unknown-archive': lambda s: s['mixed']['archive'].update(originalBytesPreserved=None),
            'retry-not-persisted': lambda s: s['mixed']['indexing'].update(failurePersisted=False),
            'retry-skipped': lambda s: s['mixed']['indexing'].update(retryAttempt=1),
            'duplicate-effect': lambda s: s['mixed']['indexing'].update(effectsObserved=9),
            'partial-freshness': lambda s: s['mixed']['indexing'].update(freshRows=7),
            'changed-original': lambda s: s['mixed']['indexing'].update(originalRowsUnchanged=False),
            'not-restored': lambda s: s['mixed']['indexing'].update(ownedRowsRestored=False),
            'missing-deadline': lambda s: s['mixed']['indexing'].pop('retryAt'),
            'invalid-deadline': lambda s: s['mixed']['indexing'].update(retryAt='SENTINEL_PRIVATE'),
            'impossible-date': lambda s: s['mixed']['indexing'].update(retryAt='2026-99-28T04:00:30Z'),
            'early-by-nanosecond': lambda s: s['mixed']['indexing'].update(claimedRetryAt='2026-10-28T04:00:30.000000999Z'),
        }
        for name, mutate in mutations.items():
            value = copy.deepcopy(good)
            mutate(value)
            with self.subTest(name=name), self.assertRaises(launcher.RehearsalFailure) as error:
                launcher.validate_mixed_evidence(value, 397)
            self.assertNotIn('SENTINEL_PRIVATE', str(error.exception))

    def test_mixed_profile_total_cannot_override_the_fixed_phase_inventory(self):
        smoke, evidence = self.receipts('mixed')
        self.assertEqual(sum(p['plannedRequests'] for p in smoke['phases']), 397)
        profile = smoke['actualApiSqlProfile']
        for key in ('handlerRequests', 'completedRequests', 'sqlFreeRequests'):
            profile[key] += 100
            profile['routes'][0][key] += 100
        # Internally consistent tracing still cannot add unexecuted work to
        # the independently fixed phase inventory.
        launcher.validate_api_sql_profile(profile, 497)
        digest = hashlib.sha256(json.dumps(smoke).encode()).hexdigest()
        evidence['localSmokeReceiptSha256'] = digest
        with self.assertRaises(launcher.RehearsalFailure):
            launcher.validate_receipts(smoke, evidence, digest, 'mixed')

    def test_final_producer_profile_scope_and_route_execution_accounting(self):
        import copy
        good, _ = self.receipts('mixed')
        profile = good['actualApiSqlProfile']
        source = Path(__file__).resolve().parents[1] / 'backend/internal/loadqualification/query_profile.go'
        scope_literal = re.search(r'queryProfileScope\s*=\s*("[^\n]+")', source.read_text()).group(1)
        actual = copy.deepcopy(profile)
        actual['scope'] = json.loads(scope_literal)
        with self.subTest(case='actual-producer-scope'):
            launcher.validate_api_sql_profile(actual, 397)
        short = copy.deepcopy(profile)
        short['queries'][0].update(count=1, commandTagRowsAffectedKnownSubtotal=1, totalMs=1)
        short.update(queryStarts=9, queryEvents=9)
        zero = copy.deepcopy(profile)
        zero['routes'][0].update(requestsWithSql=0, sqlFreeRequests=390)
        zero.update(requestsWithSql=7, sqlFreeRequests=390)
        overflow = copy.deepcopy(profile)
        overflow['queries'][0]['commandTagRowsAffectedKnownSubtotal'] = 2 ** 63
        for name, value in [('too-few-executions', short), ('zero-sql-route-with-queries', zero),
                            ('native-int64-overflow', overflow)]:
            with self.subTest(case=name), self.assertRaises(launcher.RehearsalFailure):
                launcher.validate_api_sql_profile(value, 397)

    def test_invalid_fixture_arguments_do_not_echo_private_values_or_start_anything(self):
        for args in (['--fixture', 'postgresql://SENTINEL_SECRET@remote/db'], ['--unknown=SENTINEL_SECRET']):
            out, err = io.StringIO(), io.StringIO()
            with patch('sys.argv', ['rehearse-load', *args]), patch.object(subprocess, 'run') as run, \
                    redirect_stdout(out), redirect_stderr(err), self.assertRaises(SystemExit) as exit:
                launcher.main()
            self.assertEqual(exit.exception.code, 2)
            self.assertNotIn('SENTINEL_SECRET', out.getvalue() + err.getvalue())
            run.assert_not_called()

    def test_actual_resource_or_image_drift_fails_before_workload_and_cleans_owned_container(self):
        for failure in ('resource-unbounded', 'wrong-image', 'swap-unbounded', 'cpu-unbounded', 'pids-unbounded',
                        'privileged', 'host-network', 'host-mount', 'added-capability', 'wrong-tmpfs',
                        'restart', 'extra-volume', 'public-binding', 'binding-mismatch'):
            with self.subTest(failure=failure):
                code, report, state = self.run_case(failure)
                self.assertEqual(code, 1)
                self.assertFalse(state['smoke'])
                self.assertTrue(report['cleanup'][0]['removed'])

    def test_success_uses_one_pinned_bounded_container_and_verified_cleanup(self):
        code, report, state = self.run_case()
        self.assertEqual(code, 0)
        self.assertTrue(report['passed'])
        self.assertEqual(state['removed'], ['b' * 64])
        self.assertTrue(report['cleanup'][0]['removed'])
        self.assertTrue(report['localOnly'])
        self.assertFalse(report['targetPITRQualified'])
        self.assertFalse(report['profilesQualified'])
        self.assertEqual(report['cloudResourcesCreated'], 0)
        self.assertEqual(report['ttlSeconds'], 300)
        self.assertEqual(set(report['artifacts']), {'smoke.json', 'profile-evidence.json'})
        self.assertEqual(stat.S_IMODE(state['out'].stat().st_mode), 0o700)
        self.assertEqual(stat.S_IMODE((state['out'] / 'run.json').stat().st_mode), 0o600)
        create = [args for args, _ in state['calls'] if args[0] == 'docker' and 'run' in args]
        self.assertEqual(len(create), 1)
        create = create[0]
        self.assertIn('--pull=never', create)
        self.assertIn('sha256:' + 'a' * 64, create)
        for option, value in (('--cpus', '1'), ('--memory', '512m'), ('--memory-swap', '512m'),
                              ('--pids-limit', '128'), ('--tmpfs', '/var/lib/postgresql/data:rw,size=384m'),
                              ('-p', '127.0.0.1::5432')):
            self.assertEqual(create[create.index(option) + 1], value)
        self.assertNotIn('--volume', create)
        self.assertNotIn('-v', create)
        for args, kwargs in state['calls']:
            self.assertGreater(kwargs['timeout'], 0)
            self.assertLessEqual(kwargs['timeout'], 300)
            if args[0] == 'docker' and args[1] != 'context':
                self.assertEqual(args[:3], ['docker', '--host', report['dockerEndpoint']])

    def test_waits_for_final_tcp_listener_before_bootstrap(self):
        code, report, state = self.run_case(tcp_startup=True)
        self.assertEqual(code, 0, 'socket-only initialization readiness must not start Bootstrap')
        self.assertEqual(state['unix_checks'], 0)
        self.assertEqual(state['tcp_checks'], 2)
        self.assertTrue(state['tcp_ready'])
        self.assertTrue(state['smoke'])
        self.assertTrue(report['passed'])
        self.assertTrue(report['cleanup'][0]['removed'])

    def test_lost_creation_response_reconciles_cidfile_and_exact_labels(self):
        code, report, state = self.run_case('lost-cid')
        self.assertEqual(code, 1)
        self.assertEqual(state['removed'], ['b' * 64])
        self.assertTrue(report['cleanup'][0]['removed'])
        self.assertNotIn('SENTINEL_SECRET', json.dumps(report))

    def test_lost_response_without_cidfile_reconciles_only_exact_name_and_labels(self):
        code, report, state = self.run_case('lost-name')
        self.assertEqual(code, 1)
        self.assertEqual(state['removed'], ['b' * 64])
        self.assertTrue(report['cleanup'][0]['removed'])

    def test_lost_response_with_unknown_absence_fails_closed(self):
        code, report, state = self.run_case('lost-absent')
        self.assertEqual(code, 1)
        self.assertEqual(state['removed'], [])
        self.assertTrue(report['cleanup'][0]['creationOutcomeUnknown'])
        self.assertFalse(report['cleanup'][0]['removed'])

    def test_remote_or_non_socket_endpoint_is_rejected_before_creation(self):
        for endpoint in ('ssh://cloud-docker', 'tcp://127.0.0.1:2375', 'unix:///nonexistent/docker.sock'):
            with self.subTest(endpoint=endpoint):
                code, report, state = self.run_case(endpoint=endpoint)
                self.assertEqual(code, 1)
                self.assertEqual(report['containers'], [])
                self.assertEqual(state['removed'], [])
                self.assertFalse(any('run' in args for args, _ in state['calls']))

    def test_host_and_context_environment_overrides_are_rejected_even_when_empty(self):
        for key in ('DOCKER_HOST', 'DOCKER_CONTEXT'):
            for value in ('', 'tcp://cloud:2376'):
                with self.subTest(key=key, value=value):
                    code, _, state = self.run_case(env={key: value})
                    self.assertEqual(code, 1)
                    self.assertEqual(state['calls'], [])

    def test_reserved_or_non_literal_loopback_port_is_rejected_then_cleaned(self):
        for port in ('127.0.0.1:55690', '0.0.0.0:55197', '[::1]:55197', '127.0.0.1:80', '127.0.0.1:65536'):
            with self.subTest(port=port):
                code, report, state = self.run_case(port=port)
                self.assertEqual(code, 1)
                self.assertFalse(state['smoke'])
                self.assertEqual(state['removed'], ['b' * 64])
                self.assertTrue(report['cleanup'][0]['removed'])

    def test_failed_smoke_cleans_up_without_emitting_child_output_or_sql_url(self):
        code, report, state = self.run_case('smoke')
        self.assertEqual(code, 1)
        self.assertEqual(report['failurePhase'], 'smoke')
        self.assertEqual(state['removed'], ['b' * 64])
        visible = state['stdout'] + (state['out'] / 'run.json').read_text() + (state['out'] / 'commands.log').read_text()
        self.assertNotIn('SENTINEL_SECRET', visible)
        self.assertNotIn('postgresql://', visible)
        self.assertNotIn('private response body', visible)

    def test_sigterm_and_sigint_enter_cleanup_and_restore_signal_handlers(self):
        for failure, signum in (('signal', signal.SIGTERM), ('signal-int', signal.SIGINT)):
            with self.subTest(signum=signum):
                before = signal.getsignal(signum)
                code, report, state = self.run_case(failure)
                self.assertEqual(code, 1)
                self.assertIn('signal', report['error'])
                self.assertEqual(state['removed'], ['b' * 64])
                self.assertEqual(signal.getsignal(signum), before)

    def test_identity_or_either_label_mismatch_is_never_deleted(self):
        for failure in ('identity', 'labels-kind', 'labels-run'):
            with self.subTest(failure=failure):
                code, report, state = self.run_case(failure)
                self.assertEqual(code, 1)
                self.assertEqual(state['removed'], [])
                self.assertFalse(report['cleanup'][0]['removed'])
                self.assertIn('refusing deletion', report['cleanup'][0]['error'])

    def test_cleanup_failure_makes_an_otherwise_successful_run_fail(self):
        code, report, state = self.run_case('cleanup')
        self.assertEqual(code, 1)
        self.assertFalse(report['passed'])
        self.assertFalse(report['cleanup'][0]['removed'])
        self.assertEqual(len(state['objects']), 1)
        self.assertNotIn('SENTINEL_SECRET', (state['out'] / 'run.json').read_text())

    def test_conflicting_cid_receipts_are_never_deleted(self):
        code, report, state = self.run_case('cid-mismatch')
        self.assertEqual(code, 1)
        self.assertEqual(state['removed'], [])
        self.assertIn('ID receipts differ', report['cleanup'][0]['error'])

    def test_overall_deadline_failure_still_allows_bounded_cleanup(self):
        code, report, state = self.run_case('deadline')
        self.assertEqual(code, 1)
        self.assertEqual(report['failurePhase'], 'smoke')
        self.assertIn('lifetime exceeded', report['error'])
        self.assertEqual(state['removed'], ['b' * 64])
        self.assertTrue(report['cleanup'][0]['removed'])
        for args, kwargs in state['calls']:
            if 'rm' in args:
                self.assertLessEqual(kwargs['timeout'], launcher.CLEANUP_SECONDS)

    def test_wrong_postgres_patch_version_is_rejected_then_cleaned(self):
        code, report, state = self.run_case(postgres='postgres (PostgreSQL) 16.12')
        self.assertEqual(code, 1)
        self.assertEqual(report['failurePhase'], 'readiness')
        self.assertFalse(state['smoke'])
        self.assertEqual(state['removed'], ['b' * 64])

    def test_build_failure_does_not_attempt_container_creation(self):
        code, report, state = self.run_case('build')
        self.assertEqual(code, 1)
        self.assertEqual(report['failurePhase'], 'build')
        self.assertEqual(report['cleanup'], [])
        self.assertFalse(any('run' in args for args, _ in state['calls']))

    def test_build_is_offline_and_smoke_environment_drops_provider_and_proxy_config(self):
        poison = {'DATABASE_URL': 'postgresql://secret@cloud/db', 'PGHOST': 'cloud',
                  'HTTPS_PROXY': 'http://secret@proxy', 'GOFLAGS': '-toolexec=remote',
                  'GOOGLE_APPLICATION_CREDENTIALS': '/private/credentials.json'}
        code, _, state = self.run_case(env=poison, use_path_go=True)
        self.assertEqual(code, 0)
        build = next((args, kw) for args, kw in state['calls'] if 'build' in args)
        self.assertEqual(build[0][0], '/local/path-go')
        self.assertIn('-mod=readonly', build[0])
        for key, value in (('GOPROXY', 'off'), ('GOSUMDB', 'off'), ('GOTOOLCHAIN', 'local'),
                           ('GOENV', 'off'), ('GOVCS', '*:off'), ('GOFLAGS', '')):
            self.assertEqual(build[1]['env'][key], value)
        smoke = next((args, kw) for args, kw in state['calls'] if '-mode' in args)
        self.assertLessEqual(smoke[1]['timeout'], 90)
        self.assertEqual(smoke[1]['env']['LOAD_SMOKE_DATABASE_URL'],
                         'postgresql://aggro_rehearsal_admin@127.0.0.1:55197/postgres?sslmode=disable')
        for key in poison:
            self.assertNotIn(key, smoke[1]['env'])

    def test_existing_output_is_preserved_without_starting_subprocesses(self):
        code, report, state = self.run_case(existing_out=True)
        self.assertEqual(code, 1)
        self.assertIsNone(report)
        self.assertEqual(state['calls'], [])
        self.assertEqual((state['out'] / 'keep').read_text(), 'prior evidence')


    def test_unsafe_qualification_or_plan_only_receipts_fail_and_cleanup(self):
        for failure in ('unsafe-smoke', 'unsafe-profile', 'unsafe-publication', 'missing-profile-gate',
                        'mismatched-sha', 'executed-future', 'plan-only'):
            with self.subTest(failure=failure):
                code, report, state = self.run_case(failure)
                self.assertEqual(code, 1)
                self.assertFalse(report['passed'])
                self.assertEqual(report['failurePhase'], 'smoke')
                self.assertEqual(report['error'],
                                 'local smoke receipts do not preserve execution and qualification boundaries')
                self.assertEqual(state['removed'], ['b' * 64])
                self.assertTrue(report['cleanup'][0]['removed'])
                self.assertNotIn('SENTINEL_SECRET', (state['out'] / 'run.json').read_text())

    def test_public_smoke_artifacts_fail_even_after_successful_binary_exit(self):
        code, report, state = self.run_case('public-artifact')
        self.assertEqual(code, 1)
        self.assertEqual(report['failurePhase'], 'smoke')
        self.assertEqual(state['removed'], ['b' * 64])


if __name__ == '__main__':
    unittest.main()

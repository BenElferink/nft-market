#!/usr/bin/env python3
"""Offline NFT-264 contract/regression tests; all receipt hashes/UIDs are synthetic."""
import contextlib
from copy import deepcopy
from datetime import datetime, timezone
import importlib.util
import io
import json
import os
from pathlib import Path
import socket
import stat
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('registry_preservation', Path(__file__).with_name('plan-registry-preservation.py'))
planner = importlib.util.module_from_spec(spec)
spec.loader.exec_module(planner)
NOW = datetime(2026, 10, 25, 12, tzinfo=timezone.utc)
AT = '2026-10-25T11:59:00Z'
HASH = 'e' * 64
A, B, C, D, E = [planner.PREFIX + 'public-api@sha256:' + character * 64 for character in 'abcdf']
WORKER = planner.PREFIX + 'continuous-worker@sha256:9c70b04a17859963241e82519a5d9882de9e7bd4a80c01eba95c9a1543f94daa'
SERVICE = 'projects/ben-gcloud/locations/us-central1/services/cold-api'
REVISION = 'projects/ben-gcloud/locations/us-central1/revisions/cold-api-1'


def collection(items=None, basis='observed-list'):
    return {'observedAt': AT, 'complete': True, 'evidenceSHA256': HASH, 'absenceBasis': basis, 'items': [] if items is None else items}


def container(image, name=None, resolved=None):
    return {'name': name, 'source': 'template', 'image': image, 'resolvedImage': resolved, 'resolutionSHA256': HASH if resolved else None}


def resource(name, image, parent=None):
    return {'resource': name, 'uid': 'synthetic-' + name.rsplit('/', 1)[-1], 'parent': parent, 'containers': [container(image)]}


def fixture():
    scopes = {name: collection() for name in planner.SCOPES}
    scopes['gkeWorkloads'].update(context=planner.CONTEXT, clusterUID='synthetic-cluster-uid', namespaceCoverage='all-namespaces')
    scopes['gkeWorkloads']['items'] = [resource('k8s/public/Deployment/api', A)]
    scopes['runServices']['items'] = [resource(SERVICE, B)]
    # Both native index and child references are retained; there is no traffic filter.
    scopes['runRevisions']['items'] = [resource(REVISION, C, SERVICE)]
    scopes['runExecutions']['absenceBasis'] = 'zero-parents'
    scopes['workerPoolRevisions']['absenceBasis'] = 'zero-parents'
    return {'schemaVersion': 1, 'observedAt': AT, 'repository': planner.REPOSITORY, 'scopes': scopes,
            'frozenPins': collection(), 'catalog': collection([A, B, C, D]),
            'oci': collection([{'image': image, 'children': [C] if image == B else [], 'subject': None, 'evidenceSHA256': HASH} for image in [A, B, C]]),
            'pruning': {'disposition': 'ongoing-disabled', 'dispositionSHA256': HASH,
                        'guard': {'context': planner.CONTEXT, 'resource': planner.PRUNER, 'expectedUID': planner.PRUNER_UID, 'observedUID': planner.PRUNER_UID,
                                  'suspended': True, 'idleVerified': True, 'observedAt': AT, 'evidenceSHA256': HASH}, 'coordination': None}}


def plan(value=None):
    return planner.build(fixture() if value is None else value, HASH, NOW)


def mapped(result):
    return {row['image']: row for row in result['dispositions']}


class PreservationTests(unittest.TestCase):
    def test_complete_supplied_metadata_is_review_only(self):
        result = plan()
        self.assertEqual(result['gaps'], [])
        self.assertEqual(result['status'], 'supplied-metadata-consistent')
        self.assertEqual(result['execution'], 'not-authorized')
        for key in ['authorizesDeletion', 'authorizesReactivation', 'OCIBytesVerified', 'providerProvenanceVerified']:
            self.assertIs(result[key], False)
        self.assertEqual(mapped(result)[D]['disposition'], 'preserve-unclassified')
        self.assertEqual(mapped(result)[B]['disposition'], 'preserve-required')
        self.assertEqual(mapped(result)[C]['disposition'], 'preserve-required')

    def test_no_traffic_revision_and_native_unnamed_service_preserved(self):
        result = plan()
        roots = {row['image']: row['reasons'] for row in result['requiredRoots']}
        self.assertEqual(roots[B][0]['containerName'], None)
        self.assertEqual(roots[B][0]['containerOrdinal'], 0)
        self.assertEqual(roots[C][0]['scope'], 'runRevisions')
        self.assertEqual(roots[C][0]['resource'], REVISION)

    def test_duplicate_template_runtime_records_keep_distinct_reasons(self):
        value = fixture(); duplicate = deepcopy(value['scopes']['gkeWorkloads']['items'][0])
        duplicate['containers'][0]['source'] = 'runtime'
        value['scopes']['gkeWorkloads']['items'].append(duplicate)
        reasons = next(row['reasons'] for row in plan(value)['requiredRoots'] if row['image'] == A)
        self.assertEqual([row['recordOrdinal'] for row in reasons], [0, 1])
        self.assertEqual([row['source'] for row in reasons], ['template', 'runtime'])

    def test_every_runtime_family_is_preserved_without_active_state_filter(self):
        value = fixture()
        jobs = 'projects/ben-gcloud/locations/us-central1/jobs/migrate'
        execution = 'projects/ben-gcloud/locations/us-central1/jobs/migrate/executions/migrate-1'
        pool = 'projects/ben-gcloud/locations/us-central1/workerPools/worker'
        revision = 'projects/ben-gcloud/locations/us-central1/workerPools/worker/revisions/worker-1'
        for scope, name, parent in [('runJobs', jobs, None), ('runExecutions', execution, jobs), ('workerPools', pool, None), ('workerPoolRevisions', revision, pool)]:
            value['scopes'][scope] = collection([resource(name, A, parent)])
        result = plan(value)
        self.assertEqual(result['gaps'], [])
        scopes = {reason['scope'] for row in result['requiredRoots'] for reason in row['reasons']}
        self.assertTrue(set(planner.SCOPES[:-1]) <= scopes)

    def test_child_absence_only_derived_from_fresh_complete_zero_parents(self):
        for change in ['nonzero', 'incomplete', 'stale', 'unknown', 'nohash']:
            with self.subTest(change=change):
                value = fixture(); parent = value['scopes']['runJobs']
                if change == 'nonzero': parent['items'] = [resource('projects/ben-gcloud/locations/us-central1/jobs/migrate', A)]
                if change == 'incomplete': parent['complete'] = False
                if change == 'stale': parent['observedAt'] = '2026-10-23T12:00:00Z'
                if change == 'unknown': value['scopes']['runJobs'] = None
                if change == 'nohash': parent['evidenceSHA256'] = None
                self.assertTrue(any('zero-parent absence lacks' in gap for gap in plan(value)['gaps']))

    def test_each_missing_scope_remains_gap_and_known_roots_survive(self):
        for scope in planner.SCOPES:
            with self.subTest(scope=scope):
                value = fixture(); value['scopes'][scope] = None
                result = plan(value)
                self.assertIn(scope + ': inventory unknown', result['gaps'])
                self.assertTrue(result['requiredRoots'])
                self.assertFalse(result['authorizesReactivation'])

    def test_incomplete_stale_future_and_unknown_coverage_remain_gaps(self):
        for field, setting in [('complete', False), ('complete', None), ('observedAt', '2026-10-23T12:00:00Z'), ('observedAt', '2026-10-25T12:01:00Z'), ('evidenceSHA256', None), ('absenceBasis', 'unknown')]:
            with self.subTest(field=field, setting=setting):
                value = fixture(); value['scopes']['otherConsumers'][field] = setting
                self.assertTrue(any('otherConsumers:' in gap for gap in plan(value)['gaps']))
        value = fixture(); value['observedAt'] = '2026-10-23T12:00:00Z'
        self.assertIn('inventory: stale or future collection', plan(value)['gaps'])

    def test_missing_cluster_namespace_and_resource_uid_remain_gaps(self):
        for field, setting in [('clusterUID', None), ('context', 'wrong-context'), ('namespaceCoverage', 'public-only')]:
            value = fixture(); value['scopes']['gkeWorkloads'][field] = setting
            self.assertTrue(any('exact cluster identity' in gap for gap in plan(value)['gaps']))
        value = fixture(); value['scopes']['runServices']['items'][0]['uid'] = None
        self.assertTrue(any('missing or conflicting resource UID' in gap for gap in plan(value)['gaps']))
        value = fixture(); item = deepcopy(value['scopes']['runServices']['items'][0]); item['uid'] = 'changed'
        value['scopes']['runServices']['items'].append(item)
        self.assertTrue(any('conflicting' in gap for gap in plan(value)['gaps']))

    def test_missing_parent_link_and_wrong_region_cannot_be_complete(self):
        value = fixture(); value['scopes']['runRevisions']['items'][0]['parent'] = None
        self.assertIn('runRevisions: parent inventory/link missing', plan(value)['gaps'])
        value = fixture(); value['scopes']['runServices']['items'][0]['resource'] = SERVICE.replace('us-central1', 'us-east1')
        with self.assertRaises(ValueError): plan(value)

    def test_unknown_containers_and_images_preserve_other_references(self):
        for setting in [None, []]:
            value = fixture(); value['scopes']['runServices']['items'][0]['containers'] = setting
            result = plan(value)
            self.assertIn('runServices: container inventory unknown or empty', result['gaps'])
            self.assertIn(A, mapped(result))
        value = fixture(); value['scopes']['runServices']['items'][0]['containers'][0]['image'] = None
        self.assertIn('runServices: requested image unknown', plan(value)['gaps'])

    def test_mutable_image_resolution_requires_evidence(self):
        value = fixture(); item = value['scopes']['runServices']['items'][0]['containers'][0]
        item['image'] = planner.PREFIX + 'public-api:stable'
        self.assertEqual(plan(value)['unresolvedReferences'][0]['image'], item['image'])
        item['resolvedImage'] = B
        self.assertIn('runServices: requested/resolved provenance missing', plan(value)['gaps'])
        item['resolutionSHA256'] = HASH
        self.assertEqual(plan(value)['gaps'], [])
        item['resolvedImage'] = planner.PREFIX + 'another@sha256:' + 'a' * 64
        with self.assertRaises(ValueError): plan(value)

    def test_index_child_relationship_supported_and_missing_relationship_gap(self):
        value = fixture(); value['scopes']['runServices']['items'][0]['containers'][0] = container(B, resolved=C)
        self.assertEqual(plan(value)['gaps'], [])
        value['oci']['items'][1]['children'] = []
        result = plan(value)
        self.assertIn('OCI: requested index/resolved child relationship not supplied', result['gaps'])
        self.assertEqual({B, C} & set(mapped(result)), {B, C})

    def test_frozen_static_worker_is_pin_without_runtime_claim(self):
        value = fixture(); value['frozenPins']['items'] = [{'image': WORKER, 'reason': 'published-static', 'evidenceSHA256': HASH}]
        result = plan(value)
        reason = next(row['reasons'] for row in result['requiredRoots'] if row['image'] == WORKER)
        self.assertEqual(reason, [{'scope': 'frozenPins', 'reason': 'published-static', 'ordinal': 0, 'evidenceSHA256': HASH}])
        self.assertEqual(mapped(result)[WORKER]['disposition'], 'preserve-required')
        self.assertIn('catalog: required digest is absent or not inventoried', result['gaps'])
        self.assertFalse(result['providerProvenanceVerified'])

    def test_conservative_oci_subject_parent_referrer_and_cycle_closure(self):
        value = fixture(); value['oci']['items'].append({'image': E, 'children': [], 'subject': B, 'evidenceSHA256': HASH})
        value['catalog']['items'].append(E)
        value['oci']['items'][2]['children'] = [B]  # Synthetic cycle remains bounded.
        result = plan(value)
        self.assertEqual(result['gaps'], [])
        self.assertEqual(mapped(result)[E]['disposition'], 'preserve-required')
        self.assertIn({'kind': 'parent-or-referrer', 'from': B}, mapped(result)[E]['reasons'])

    def test_known_referrer_retained_when_root_node_is_missing(self):
        value = fixture(); value['oci']['items'] = [row for row in value['oci']['items'] if row['image'] != A]
        value['oci']['items'].append({'image': E, 'children': [], 'subject': A, 'evidenceSHA256': HASH})
        value['catalog']['items'].append(E)
        result = plan(value)
        self.assertIn('OCI: required manifest metadata missing', result['gaps'])
        self.assertEqual(mapped(result)[E]['disposition'], 'preserve-required')

    def test_known_unreferenced_oci_metadata_stays_unclassified_preserved(self):
        value = fixture(); value['oci']['items'].append({'image': E, 'children': [D], 'subject': None, 'evidenceSHA256': None})
        result = plan(value)
        self.assertEqual(mapped(result)[E]['disposition'], 'preserve-unclassified')
        self.assertIn('OCI: manifest provenance missing', result['gaps'])

    def test_missing_catalog_and_oci_coverage_never_remove_roots(self):
        value = fixture(); value['catalog'] = None; value['oci'] = None
        result = plan(value)
        self.assertEqual(set(mapped(result)), {A, B, C})
        self.assertTrue(all(row['disposition'] == 'preserve-required' for row in result['dispositions']))
        self.assertTrue(result['gaps'])

    def test_external_image_preserved_without_registry_classification(self):
        value = fixture(); external = 'docker.io/example/helper@sha256:' + '9' * 64
        value['scopes']['otherConsumers']['items'] = [resource('ci/frozen/helper', external)]
        result = plan(value)
        self.assertEqual(mapped(result)[external]['disposition'], 'outside-registry-preserve-reference')
        self.assertFalse(result['authorizesDeletion'])

    def test_unknown_pruning_disposition_is_honest_gap(self):
        value = fixture(); value['pruning'].update(disposition='unknown', dispositionSHA256=None)
        result = plan(value)
        self.assertEqual(result['pruningDisposition'], 'unknown')
        self.assertTrue(any('undecided' in gap for gap in result['gaps']))
        self.assertFalse(result['authorizesReactivation'])

    def test_exact_suspended_idle_fresh_guard_required(self):
        for field, setting in [('expectedUID', None), ('observedUID', 'replacement'), ('suspended', False), ('idleVerified', False), ('evidenceSHA256', None), ('observedAt', '2026-10-23T12:00:00Z'), ('resource', 'k8s/registry-cleanup/CronJob/other')]:
            with self.subTest(field=field):
                value = fixture(); value['pruning']['guard'][field] = setting
                self.assertTrue(any('exact-UID fresh suspended/idle guard' in gap for gap in plan(value)['gaps']))
        value = fixture(); value['pruning']['guard'].update(expectedUID='replacement', observedUID='replacement')
        self.assertTrue(any('exact-UID fresh suspended/idle guard' in gap for gap in plan(value)['gaps']))
        value = fixture(); value['pruning']['guard'] = None
        self.assertIn('pruning: suspension guard unknown', plan(value)['gaps'])

    def test_reviewed_coordination_is_evidence_not_reactivation_authority(self):
        value = fixture(); value['pruning'].update(disposition='reviewed-shared-coordination', coordination={'outsideGKE': True, 'allActorsCovered': True, 'lockResource': 'object/registry-publication-lock', 'observedAt': AT, 'evidenceSHA256': HASH})
        self.assertEqual(plan(value)['gaps'], [])
        self.assertFalse(plan(value)['authorizesReactivation'])
        for field, setting in [('outsideGKE', False), ('allActorsCovered', False), ('lockResource', 'k8s/registry-cleanup/Lease/retention'), ('evidenceSHA256', None)]:
            changed = deepcopy(value); changed['pruning']['coordination'][field] = setting
            self.assertTrue(any('coordination unqualified' in gap for gap in plan(changed)['gaps']))

    def test_strict_schema_refuses_payloads_and_invalid_immutable_pins(self):
        for mutate in [lambda v: v.update(credentials='do-not-print'), lambda v: v.update(schemaVersion=True), lambda v: v['frozenPins']['items'].append({'image': planner.PREFIX + 'api:latest', 'reason': 'recovery', 'evidenceSHA256': HASH}), lambda v: v['scopes']['runServices'].update(complete=1), lambda v: v['scopes']['runServices']['items'][0]['containers'][0].update(image='https://user:password@example.invalid/image')]:
            value = fixture(); mutate(value)
            with self.assertRaises(ValueError): plan(value)

    def test_build_has_no_network_subprocess_or_environment_access(self):
        class NoEnvironment(dict):
            def __getitem__(self, key):
                raise AssertionError('environment forbidden')

            def get(self, *args):
                raise AssertionError('environment forbidden')

        with patch.object(socket, 'socket', side_effect=AssertionError('network forbidden')), patch.object(subprocess, 'Popen', side_effect=AssertionError('subprocess forbidden')), patch.object(os, 'getenv', side_effect=AssertionError('environment forbidden')), patch.object(os, 'environ', NoEnvironment()):
            self.assertEqual(plan()['gaps'], [])


class CLITests(unittest.TestCase):
    def invoke(self, value, *extra):
        with tempfile.TemporaryDirectory(prefix='nft264-test-') as directory:
            path = Path(directory) / 'inventory.json'; path.write_text(json.dumps(value))
            out, err = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                code = planner.main(['--inventory', str(path), '--now', '2026-10-25T12:00:00Z', *extra])
            return code, out.getvalue(), err.getvalue()

    def test_cli_complete_and_incomplete_exit_status(self):
        code, output, error = self.invoke(fixture())
        self.assertEqual((code, error), (0, ''))
        self.assertFalse(json.loads(output)['authorizesDeletion'])
        value = fixture(); value['pruning']['disposition'] = 'unknown'
        code, output, error = self.invoke(value)
        self.assertEqual((code, error), (2, ''))
        self.assertTrue(json.loads(output)['gaps'])

    def test_cli_exclusive_mode0600_output(self):
        with tempfile.TemporaryDirectory(prefix='nft264-test-') as directory:
            target = Path(directory) / 'packet.json'
            code, output, error = self.invoke(fixture(), '--out', str(target))
            self.assertEqual((code, output, error), (0, '', ''))
            self.assertEqual(stat.S_IMODE(target.stat().st_mode), 0o600)
            original = target.read_bytes()
            code, output, error = self.invoke(fixture(), '--out', str(target))
            self.assertEqual(code, 1); self.assertEqual(target.read_bytes(), original)
            self.assertNotIn(str(target), error)

    def test_reader_duplicate_nonfinite_symlink_and_size_refused(self):
        with tempfile.TemporaryDirectory(prefix='nft264-test-') as directory:
            path = Path(directory) / 'input.json'
            for content in ['{"duplicate":1,"duplicate":2}', '{"value":NaN}']:
                path.write_text(content)
                with self.assertRaises(ValueError): planner.read(path)
            path.write_text('{}')
            alias = path.with_name('alias.json'); alias.symlink_to(path)
            with self.assertRaises(ValueError): planner.read(alias)
            with patch.object(planner, 'MAX_BYTES', 1):
                with self.assertRaises(ValueError): planner.read(path)

    def test_reader_detects_change_during_read(self):
        with tempfile.TemporaryDirectory(prefix='nft264-test-') as directory:
            path = Path(directory) / 'input.json'; path.write_text('{}')
            original = os.fstat
            calls = []

            def changed(fd):
                value = original(fd); calls.append(fd)
                if len(calls) == 2:
                    return SimpleNamespace(st_size=value.st_size, st_mtime_ns=value.st_mtime_ns + 1, st_ctime_ns=value.st_ctime_ns)
                return value

            with patch.object(planner.os, 'fstat', side_effect=changed):
                with self.assertRaisesRegex(ValueError, 'Input changed'):
                    planner.read(path)

    def test_cli_refuses_unrecognized_secret_fields_without_echo(self):
        value = fixture(); value['payload'] = 'SENSITIVE-SENTINEL'
        code, output, error = self.invoke(value)
        self.assertEqual((code, output), (1, ''))
        self.assertNotIn('SENSITIVE-SENTINEL', error)
        self.assertNotIn('payload', error)
        self.assertIn('raw metadata withheld', error)

    def test_evidence_payload_is_refused_without_echo(self):
        value = fixture(); value['oci']['items'][0]['evidenceSHA256'] = 'SENSITIVE-SENTINEL'
        code, output, error = self.invoke(value)
        self.assertEqual((code, output), (1, ''))
        self.assertNotIn('SENSITIVE-SENTINEL', error)

    def test_no_apply_mode(self):
        with contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(SystemExit) as error:
                planner.main(['--inventory', 'unused', '--apply'])
        self.assertEqual(error.exception.code, 2)


if __name__ == '__main__':
    unittest.main()

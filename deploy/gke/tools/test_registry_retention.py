"""Offline safety/behavior tests. Never invokes gcloud, kubectl, or live HTTP."""
import copy
from datetime import timedelta
import hashlib
import json
import threading
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import registry_retention as r

PACKAGE = 'public-api'
OCI = 'application/vnd.oci.image.manifest.v1+json'
INDEX = 'application/vnd.oci.image.index.v1+json'


def sha(value):
    return 'sha256:' + hashlib.sha256(value.encode()).hexdigest()


def blob(seed, media='application/vnd.oci.image.config.v1+json'):
    return {'digest': sha(seed), 'mediaType': media, 'size': len(seed)}


def encoded_manifest(seed, children=None, subject=None):
    obj = {'schemaVersion': 2, 'mediaType': INDEX if children else OCI, 'annotations': {'test': seed}}
    if children:
        obj['manifests'] = [dict(digest=node.digest, mediaType=node.media_type, size=node.size) for node in children]
    else:
        obj['config'] = blob(seed)
        obj['layers'] = [blob(seed + '-layer', 'application/vnd.oci.image.layer.v1.tar+gzip')]
    if subject:
        obj['subject'] = dict(digest=subject.digest, mediaType=subject.media_type, size=subject.size)
    data = r.canonical(obj).encode()
    digest = 'sha256:' + hashlib.sha256(data).hexdigest()
    return digest, data, obj['mediaType']


def manifest(seed, children=None, subject=None):
    return r.parse_manifest(*encoded_manifest(seed, children, subject))


def dataset(n=5, shared=None, package=PACKAGE):
    graph, versions, roots = {}, [], []
    for i in range(n):
        leaf = manifest(f'platform-{i}')
        attestation = manifest(f'attestation-{i}', subject=leaf)
        nodes = [leaf, attestation] + ([shared] if shared else [])
        root = manifest(f'index-{i}', nodes)
        roots.append(root.digest)
        for node in nodes + [root]:
            graph[node.digest] = node
        for node in [leaf, attestation, root]:
            versions.append(r.Version(package, node.digest, (f'v1.0.{i}',) if node == root else (),
                                      f'2026-10-{10+i:02d}T00:00:00Z', node.media_type))
    if shared:
        versions.append(r.Version(package, shared.digest, (), '2026-10-09T00:00:00Z', shared.media_type))
    return versions, {package: graph}, roots


def plan(versions, graph, live=None):
    return r.plan_retention(versions, graph, live or {}, packages=(PACKAGE,))


def replace_version(versions, digest, **fields):
    return [r.Version(**{**row.__dict__, **fields}) if row.digest == digest else row for row in versions]


def dep(image, kind='Deployment', name='api', namespace='public', desired=1):
    return {'kind': kind, 'metadata': {'name': name, 'namespace': namespace, 'uid': name + '-uid', 'generation': 2},
            'spec': {'replicas': desired, 'template': {'spec': {'containers': [{'name': 'app', 'image': image}]}}},
            'status': {'observedGeneration': 2, 'replicas': desired, 'readyReplicas': desired,
                       'updatedReplicas': desired, 'availableReplicas': desired}}


def pod(image, digest=None, name='api-pod'):
    return {'kind': 'Pod', 'metadata': {'name': name, 'namespace': 'public', 'uid': name + '-uid'},
            'spec': {'containers': [{'name': 'app', 'image': image}]},
            'status': {'phase': 'Running', 'conditions': [{'type': 'Ready', 'status': 'True'}],
                       'containerStatuses': [{'name': 'app', 'ready': True,
                           'imageID': 'containerd://' + (digest or image.split('@')[1]), 'state': {'running': {}}}]}}


class PlannerTests(unittest.TestCase):
    def test_strict_three_keeps_newest_and_deployed_with_complete_graph(self):
        versions, graph, roots = dataset()
        result = plan(versions, graph, {PACKAGE: {roots[0]}}).packages[0]
        self.assertEqual(set(result.keep_roots), {roots[0], roots[3], roots[4]})
        self.assertEqual({tag for tag, _ in result.delete_tags}, {'v1.0.1', 'v1.0.2'})
        self.assertEqual(len(result.delete_versions), 6)
        for root in roots[1:3]:
            self.assertIn(root, result.delete_versions)
            for child in graph[PACKAGE][root].children:
                self.assertLess(result.delete_versions.index(root), result.delete_versions.index(child))
        self.assertFalse(set(result.delete_versions) & r.closure(result.keep_roots, graph[PACKAGE]))

    def test_retains_newest_three_with_no_live_refs(self):
        versions, graph, roots = dataset()
        result = plan(versions, graph).packages[0]
        self.assertEqual(result.keep_roots, tuple(reversed(roots[-3:])))
        self.assertEqual(len(result.delete_tags), 2)

    def test_current_and_latest_aliases_are_protected_even_when_old(self):
        versions, graph, roots = dataset(6)
        versions = replace_version(versions, roots[0], tags=('v1.0.0', 'current'))
        versions = replace_version(versions, roots[1], tags=('v1.0.1', 'latest'))
        result = plan(versions, graph).packages[0]
        self.assertEqual(set(result.keep_roots), {roots[0], roots[1], roots[5]})

    def test_more_than_three_protected_refuses_instead_of_exceeding_limit(self):
        versions, graph, roots = dataset(5)
        with self.assertRaisesRegex(r.SafetyError, 'exceed three'):
            plan(versions, graph, {PACKAGE: set(roots[:3])})

    def test_multiple_tags_on_one_root_count_once_and_old_tags_all_deleted(self):
        versions, graph, roots = dataset()
        versions = replace_version(versions, roots[0], tags=('v1.0.0', 'release-alias'))
        result = plan(versions, graph).packages[0]
        self.assertEqual(len(result.keep_roots), 3)
        self.assertEqual({tag for tag, digest in result.delete_tags if digest == roots[0]}, {'v1.0.0', 'release-alias'})

    def test_shared_child_and_unrelated_untagged_are_preserved(self):
        shared = manifest('shared')
        versions, graph, roots = dataset(shared=shared)
        orphan = manifest('unrelated', subject=shared)
        graph[PACKAGE][orphan.digest] = orphan
        versions.append(r.Version(PACKAGE, orphan.digest, (), '2026-10-01T00:00:00Z', OCI))
        result = plan(versions, graph).packages[0]
        self.assertNotIn(shared.digest, result.delete_versions)
        self.assertNotIn(orphan.digest, result.delete_versions)
        self.assertIn(orphan.digest, result.preserved_untagged)

    def test_unrelated_untagged_parent_protects_an_old_root_child(self):
        versions, graph, roots = dataset()
        old_leaf = graph[PACKAGE][graph[PACKAGE][roots[0]].children[0]]
        orphan_parent = manifest('outside-parent', [old_leaf])
        versions.append(r.Version(PACKAGE, orphan_parent.digest, (), '2026-10-01T00:00:00Z', INDEX))
        graph[PACKAGE][orphan_parent.digest] = orphan_parent
        result = plan(versions, graph).packages[0]
        self.assertNotIn(old_leaf.digest, result.delete_versions)
        self.assertIn(roots[0], result.delete_versions)

    def test_standalone_attestation_of_a_kept_root_is_preserved(self):
        versions, graph, roots = dataset()
        extra = manifest('unindexed-attestation', subject=graph[PACKAGE][roots[-1]])
        versions.append(r.Version(PACKAGE, extra.digest, (), '2026-10-01T00:00:00Z', OCI))
        graph[PACKAGE][extra.digest] = extra
        self.assertNotIn(extra.digest, plan(versions, graph).packages[0].delete_versions)

    def test_live_platform_infers_owning_tagged_root(self):
        versions, graph, roots = dataset()
        old_leaf = graph[PACKAGE][roots[0]].children[0]
        result = plan(versions, graph, {PACKAGE: {old_leaf}}).packages[0]
        self.assertIn(roots[0], result.keep_roots)

    def test_live_root_covers_shared_runtime_child_without_protecting_all_ancestors(self):
        shared = manifest('shared')
        versions, graph, roots = dataset(shared=shared)
        result = plan(versions, graph, {PACKAGE: {roots[-1], shared.digest}}).packages[0]
        self.assertEqual(len(result.keep_roots), 3)

    def test_missing_live_digest_or_unrooted_live_image_refuses(self):
        versions, graph, roots = dataset()
        with self.assertRaisesRegex(r.SafetyError, 'missing from registry'):
            plan(versions, graph, {PACKAGE: {sha('missing')}})
        orphan = manifest('outside')
        graph[PACKAGE][orphan.digest] = orphan
        versions.append(r.Version(PACKAGE, orphan.digest, (), '2026-10-01T00:00:00Z', OCI))
        with self.assertRaisesRegex(r.SafetyError, 'no tagged release root'):
            plan(versions, graph, {PACKAGE: {orphan.digest}})

    def test_ambiguous_tag_refuses(self):
        versions, graph, roots = dataset()
        versions = replace_version(versions, roots[0], tags=('v1.0.4',))
        with self.assertRaisesRegex(r.SafetyError, 'Ambiguous registry tag'):
            plan(versions, graph)

    def test_missing_or_inconsistent_graph_refuses(self):
        versions, graph, roots = dataset()
        graph[PACKAGE].pop(roots[0])
        with self.assertRaisesRegex(r.SafetyError, 'Incomplete OCI graph'):
            plan(versions, graph)
        versions, graph, roots = dataset()
        child = graph[PACKAGE][roots[0]].children[0]
        graph[PACKAGE][child] = r.Manifest(**{**graph[PACKAGE][child].__dict__, 'size': 1})
        with self.assertRaisesRegex(r.SafetyError, 'descriptor does not match'):
            plan(versions, graph)

    def test_unknown_media_or_equal_newest_time_refuses(self):
        versions, graph, roots = dataset()
        versions = replace_version(versions, roots[0], media_type='application/unknown')
        with self.assertRaises(r.SafetyError):
            plan(versions, graph)
        versions, graph, roots = dataset()
        versions = replace_version(versions, roots[-2], created='2026-10-14T00:00:00Z')
        with self.assertRaisesRegex(r.SafetyError, 'ambiguous'):
            plan(versions, graph)

    def test_fewer_than_three_and_absent_worker_are_valid(self):
        versions, graph, roots = dataset(2)
        result = r.plan_retention(versions, graph, {}, packages=(PACKAGE, 'registry-retention'))
        self.assertEqual(len(result.packages[0].keep_roots), 2)
        self.assertEqual(result.packages[1].keep_roots, ())
        with self.assertRaisesRegex(r.SafetyError, 'Missing catalog'):
            r.plan_retention(versions, graph, {'registry-retention': {sha('absent')}}, packages=('registry-retention',))

    def test_only_strict_three_and_allowlist_are_supported(self):
        versions, graph, _ = dataset()
        for kwargs in ({'keep': 4}, {'packages': ('postgres',)}, {'packages': ()}):
            with self.assertRaises(r.SafetyError):
                r.plan_retention(versions, graph, {}, **kwargs)


class ManifestTests(unittest.TestCase):
    def test_exact_bytes_digest_is_required(self):
        digest, data, media = encoded_manifest('a')
        with self.assertRaisesRegex(r.SafetyError, 'digest verification'):
            r.parse_manifest(digest, data + b' ', media)

    def test_unknown_schema_media_and_duplicate_json_keys_refuse(self):
        for raw in (b'{"schemaVersion":2,"schemaVersion":2}', r.canonical({'schemaVersion': 1}).encode(),
                    r.canonical({'schemaVersion': 2, 'mediaType': 'unknown'}).encode()):
            with self.subTest(raw=raw):
                with self.assertRaises(r.SafetyError):
                    r.parse_manifest('sha256:' + hashlib.sha256(raw).hexdigest(), raw, OCI)

    def test_external_descriptors_and_bad_size_refuse(self):
        for extra in ({'urls': ['https://bad.example/']}, {'data': 'abcd'}, {'size': -1}, {'digest': 'sha512:abcd'}):
            row = {**blob('a'), **extra}
            with self.subTest(extra=extra), self.assertRaises(r.SafetyError):
                r.descriptor(row)

    def test_subject_and_index_descriptors_are_retained(self):
        leaf = manifest('a')
        attestation = manifest('attest', subject=leaf)
        root = manifest('index', [leaf, attestation])
        self.assertEqual(attestation.subject, leaf.digest)
        self.assertEqual(set(root.children), {leaf.digest, attestation.digest})


    def test_embedded_empty_config_is_verified(self):
        raw = b'{}'
        desc = {'digest': 'sha256:' + hashlib.sha256(raw).hexdigest(),
                'mediaType': 'application/vnd.oci.empty.v1+json', 'size': 2, 'data': 'e30='}
        self.assertEqual(r.descriptor(desc), (desc['digest'], desc['mediaType'], 2))
        for update in ({'data': 'e31='}, {'size': 3}, {'data': '@@@'}, {'urls': None}):
            with self.subTest(update=update), self.assertRaises(r.SafetyError):
                r.descriptor({**desc, **update})


class WorkloadTests(unittest.TestCase):
    def setUp(self):
        self.versions, self.graph, self.roots = dataset()
        self.image = r.PREFIX + PACKAGE + '@' + self.roots[-1]

    def collect(self, objects):
        return r.workload_snapshot(objects, self.versions)

    def test_digest_and_tag_resolution_and_mismatch(self):
        self.assertEqual(r.resolve_image(r.PREFIX + PACKAGE + ':v1.0.4', self.versions), (PACKAGE, self.roots[-1]))
        self.assertEqual(r.resolve_image(self.image, self.versions), (PACKAGE, self.roots[-1]))
        with self.assertRaises(r.SafetyError):
            r.resolve_image(r.PREFIX + PACKAGE + ':v1.0.0@' + self.roots[-1], self.versions)
        for ref in (r.PREFIX + PACKAGE, r.PREFIX + PACKAGE + ':missing', r.PREFIX + 'unknown:v1',
                    r.PREFIX + PACKAGE + '@sha256:bad', r.PREFIX + PACKAGE + ':a b'):
            with self.subTest(ref=ref), self.assertRaises(r.SafetyError):
                r.resolve_image(ref, self.versions)

    def test_controller_template_pod_platform_init_and_ephemeral_are_protected(self):
        obj = pod(self.image, self.graph[PACKAGE][self.roots[-1]].children[0])
        init_image = r.PREFIX + PACKAGE + '@' + self.roots[0]
        obj['spec']['initContainers'] = [{'name': 'init', 'image': init_image}]
        obj['status']['initContainerStatuses'] = [{'name': 'init', 'imageID': init_image, 'state': {'terminated': {'exitCode': 0}}}]
        obj['spec']['ephemeralContainers'] = [{'name': 'debug', 'image': r.PREFIX + PACKAGE + ':v1.0.1'}]
        live, _ = self.collect([dep(self.image), obj])
        self.assertTrue({self.roots[-1], self.roots[0], self.roots[1]} <= live[PACKAGE])

    def test_restartable_init_needs_ready_runtime_status(self):
        obj = pod(self.image)
        obj['spec']['initContainers'] = [{'name': 'sidecar', 'image': self.image, 'restartPolicy': 'Always'}]
        obj['status']['initContainerStatuses'] = [{'name': 'sidecar', 'imageID': self.image, 'ready': False}]
        with self.assertRaisesRegex(r.SafetyError, 'not ready'):
            self.collect([obj])
        obj['status']['initContainerStatuses'][0]['ready'] = True
        self.assertIn(self.roots[-1], self.collect([obj])[0][PACKAGE])

    def test_scaled_zero_historical_rs_ignored_but_live_rs_protected(self):
        obj = dep(r.PREFIX + PACKAGE + ':missing', kind='ReplicaSet', desired=0)
        self.assertFalse(self.collect([obj])[0][PACKAGE])
        obj['spec']['replicas'] = obj['status']['replicas'] = 1
        with self.assertRaises(r.SafetyError):
            self.collect([obj])

    def test_scaled_zero_desired_deployment_still_protects_template(self):
        self.assertIn(self.roots[-1], self.collect([dep(self.image, desired=0)])[0][PACKAGE])

    def test_controller_rollout_unobserved_generation_and_pod_unready_refuse(self):
        for field, value in (('readyReplicas', 0), ('updatedReplicas', 0), ('observedGeneration', 1), ('replicas', 2)):
            obj = dep(self.image)
            obj['status'][field] = value
            with self.subTest(field=field), self.assertRaises(r.SafetyError):
                self.collect([obj])
        obj = pod(self.image)
        obj['status']['phase'] = 'Pending'
        with self.assertRaises(r.SafetyError):
            self.collect([obj])
        obj = pod(self.image)
        del obj['status']['containerStatuses'][0]['imageID']
        with self.assertRaises(r.SafetyError):
            self.collect([obj])

    def test_terminal_pods_jobs_and_suspended_cron_ignore_history(self):
        obj = pod(r.PREFIX + PACKAGE + ':missing', self.roots[0])
        obj['status']['phase'] = 'Succeeded'
        cron = {'kind': 'CronJob', 'metadata': {'name': 'job', 'namespace': 'console', 'uid': 'cron-uid'},
                'spec': {'suspend': True, 'jobTemplate': {'spec': {'template': {'spec': {'containers': [{'name': 'job', 'image': self.image}]}}}}}}
        job = dep(r.PREFIX + PACKAGE + ':missing', kind='Job')
        job['status'] = {'conditions': [{'type': 'Complete', 'status': 'True'}]}
        self.assertFalse(self.collect([obj, cron, job])[0][PACKAGE])
        cron['spec']['suspend'] = False
        self.assertIn(self.roots[-1], self.collect([cron])[0][PACKAGE])

    def test_active_job_template_and_daemon_stateful_controllers(self):
        job = dep(self.image, kind='Job')
        job['status'] = {'active': 1}
        self.assertIn(self.roots[-1], self.collect([job])[0][PACKAGE])
        daemon = dep(self.image, kind='DaemonSet')
        daemon['status'] = dict(observedGeneration=2, desiredNumberScheduled=1, currentNumberScheduled=1,
                                updatedNumberScheduled=1, numberReady=1, numberAvailable=1)
        stateful = dep(self.image, kind='StatefulSet', name='stateful')
        stateful['status'].update(currentRevision='new', updateRevision='new')
        self.assertIn(self.roots[-1], self.collect([daemon, stateful])[0][PACKAGE])
        stateful['status']['currentRevision'] = 'old'
        with self.assertRaises(r.SafetyError):
            self.collect([stateful])

    def test_snapshot_changes_with_target_image_and_ignores_irrelevant_timestamps(self):
        obj = dep(self.image)
        _, before = self.collect([obj])
        obj['metadata']['resourceVersion'] = 'different'
        obj['status']['lastTransitionTime'] = 'later'
        self.assertEqual(before, self.collect([obj])[1])
        obj['spec']['template']['spec']['containers'][0]['image'] = r.PREFIX + PACKAGE + ':v1.0.0'
        self.assertNotEqual(before, self.collect([obj])[1])


class FakeRegistry:
    def __init__(self, n=5):
        self.versions, self.manifests, self.roots = dataset(n)
        self.repo = {'name': r.RESOURCE, 'format': 'DOCKER', 'dockerConfig': {'immutableTags': True},
                     'vulnerabilityScanningConfig': {'enablementConfig': 'DISABLED'}}
        self.calls = []
        self.fail_tag = False
        self.fail_version = False
        self.precondition = 0
        self.after_catalog = None
        self.readback_lag = 0
        self.lagged = None
        self.uncertain_toggle = False

    def get_repository(self):
        return copy.deepcopy(self.repo)

    def catalog(self):
        if self.after_catalog:
            hook, self.after_catalog = self.after_catalog, None
            hook(self)
        if self.lagged and self.readback_lag:
            self.readback_lag -= 1
            return self.lagged
        rows = sorted((row.package, row.digest, list(row.tags), row.created, row.media_type) for row in self.versions)
        return tuple(sorted(self.versions, key=lambda row: (row.package, row.digest))), r.canonical(rows)

    def graph(self, versions, packages):
        return copy.deepcopy(self.manifests)

    def immutable(self, enabled):
        self.calls.append(('immutable', enabled))
        self.repo['dockerConfig']['immutableTags'] = enabled
        if not enabled and self.uncertain_toggle:
            raise r.SafetyError('uncertain PATCH outcome')

    def delete_tag(self, package, tag):
        self.calls.append(('tag', package, tag))
        if self.fail_tag:
            raise r.HTTPFailure(403, 'PERMISSION_DENIED')
        before = self.catalog()
        self.versions = [r.Version(**{**row.__dict__, 'tags': tuple(t for t in row.tags if t != tag)}) for row in self.versions]
        self.lagged = before

    def delete_version(self, package, digest, force=False):
        self.calls.append(('version', package, digest, force))
        if self.fail_version:
            raise r.HTTPFailure(403, 'PERMISSION_DENIED')
        if self.precondition:
            self.precondition -= 1
            raise r.HTTPFailure(400, 'FAILED_PRECONDITION')
        before = self.catalog()
        self.versions = [row for row in self.versions if row.digest != digest]
        self.lagged = before
        return {'name': 'operation'}

    def wait_operation(self, operation, check):
        self.calls.append(('wait', operation['name']))
        check()


class FakeKube:
    def __init__(self, registry):
        self.items = [dep(r.PREFIX + PACKAGE + '@' + registry.roots[-1])]
        self.calls = 0

    def objects(self, namespaces):
        self.calls += 1
        return copy.deepcopy(self.items)


class FakeLock:
    def __init__(self):
        self.calls = 0
        self.fail_at = None

    def check_health(self):
        pass

    def check(self):
        self.calls += 1
        if self.fail_at and self.calls >= self.fail_at:
            raise r.SafetyError('lost lock')


class ApplyTests(unittest.TestCase):
    def setUp(self):
        self.registry = FakeRegistry()
        self.kube = FakeKube(self.registry)
        self.lock = FakeLock()
        self.sleep = patch.object(r.time, 'sleep')
        self.sleep.start()
        self.addCleanup(self.sleep.stop)

    def apply(self, **kwargs):
        return r.execute(self.registry, self.kube, (PACKAGE,), apply=True, allow_immutability_change=True,
                         lock=self.lock, **kwargs)

    def test_default_dry_run_performs_no_mutation(self):
        r.execute(self.registry, self.kube, (PACKAGE,))
        self.assertEqual(self.registry.calls, [])

    def test_apply_keeps_three_and_restores_policy_with_parent_completion_before_child(self):
        result = self.apply()
        roots = {row.digest for row in self.registry.versions if row.tags}
        self.assertEqual(roots, set(self.registry.roots[-3:]))
        self.assertEqual(self.registry.calls[0], ('immutable', False))
        self.assertEqual(self.registry.calls[-1], ('immutable', True))
        self.assertEqual(self.registry.repo['vulnerabilityScanningConfig'], {'enablementConfig': 'DISABLED'})
        self.assertGreater(self.kube.calls, len(result.packages[0].delete_tags) + len(result.packages[0].delete_versions))
        calls = self.registry.calls
        for index, call in enumerate(calls):
            if call[0] == 'version':
                self.assertEqual(calls[index + 1][0], 'wait')

    def test_version_failure_restores(self):
        for field in ('fail_version',):
            self.setUp()
            setattr(self.registry, field, True)
            with self.subTest(field=field), self.assertRaises(r.HTTPFailure):
                self.apply()
            self.assertTrue(self.registry.repo['dockerConfig']['immutableTags'])
            self.assertEqual(self.registry.calls[-1], ('immutable', True))

    def test_uncertain_disabling_patch_still_restores(self):
        self.registry.uncertain_toggle = True
        with self.assertRaisesRegex(r.SafetyError, 'uncertain PATCH'):
            self.apply()
        self.assertEqual(self.registry.calls, [('immutable', False), ('immutable', True)])

    def test_permission_or_transport_error_is_not_retried_as_parent_lag(self):
        self.registry.fail_version = True
        with self.assertRaises(r.HTTPFailure):
            self.apply()
        self.assertEqual(sum(call[0] == 'version' for call in self.registry.calls), 1)

    def test_parent_eventual_reference_error_is_bounded_and_revalidated(self):
        self.registry.precondition = 2
        self.apply()
        self.assertEqual(self.registry.precondition, 0)
        self.assertTrue(self.registry.repo['dockerConfig']['immutableTags'])

    def test_eventual_catalog_readback_accepts_old_then_expected_only(self):
        original = self.registry.delete_version
        def delayed(package, digest, force=False):
            operation = original(package, digest, force)
            self.registry.readback_lag = 2
            return operation
        self.registry.delete_version = delayed
        self.apply()
        self.assertEqual(len({row.digest for row in self.registry.versions if row.tags}), 3)

    def test_drift_after_root_delete_aborts_before_another_delete_and_restores(self):
        original = self.registry.delete_version
        def drift(package, digest, force=False):
            operation = original(package, digest, force)
            self.registry.versions.append(r.Version(PACKAGE, sha('new-push'), (), '2026-10-20T00:00:00Z', OCI))
            return operation
        self.registry.delete_version = drift
        with self.assertRaisesRegex(r.SafetyError, 'catalog drift'):
            self.apply()
        self.assertEqual(sum(call[0] == 'version' for call in self.registry.calls), 1)
        self.assertTrue(self.registry.repo['dockerConfig']['immutableTags'])

    def test_workload_change_before_second_delete_aborts(self):
        original = self.registry.delete_version
        def change(package, digest, force=False):
            operation = original(package, digest, force)
            self.kube.items[0]['metadata']['generation'] += 1
            return operation
        self.registry.delete_version = change
        with self.assertRaises(r.SafetyError):
            self.apply()
        self.assertEqual(sum(call[0] == 'version' for call in self.registry.calls), 1)
        self.assertTrue(self.registry.repo['dockerConfig']['immutableTags'])

    def test_failed_restoration_reports_critical_gap(self):
        original = self.registry.immutable
        def fail_restore(enabled):
            if enabled:
                raise r.SafetyError('unreachable API')
            return original(enabled)
        self.registry.immutable = fail_restore
        with self.assertRaisesRegex(r.SafetyError, 'CRITICAL.*restoration'):
            self.apply()

    def test_apply_needs_lease_and_explicit_immutability_authorization(self):
        with self.assertRaisesRegex(r.SafetyError, 'requires the shared'):
            r.execute(self.registry, self.kube, (PACKAGE,), apply=True, allow_immutability_change=True)
        with self.assertRaisesRegex(r.SafetyError, 'allow-immutability'):
            r.execute(self.registry, self.kube, (PACKAGE,), apply=True, lock=self.lock)
        self.assertFalse(self.registry.calls)

    def test_mutable_starting_repository_refuses(self):
        self.registry.repo['dockerConfig']['immutableTags'] = False
        with self.assertRaisesRegex(r.SafetyError, 'start with immutable'):
            self.apply()
        self.assertFalse(self.registry.calls)


    def test_atomic_root_deletion_forces_only_exact_obsolete_tagged_roots(self):
        self.apply()
        deletes = [call for call in self.registry.calls if call[0] == 'version']
        for _, package, digest, force in deletes:
            self.assertEqual(force, digest in self.registry.roots[:2])
        self.assertFalse(any(call[0] == 'tag' for call in self.registry.calls))

    def test_unexpected_new_tag_cannot_be_removed_by_force(self):
        _, fingerprint = self.registry.catalog()
        digest = self.registry.roots[0]
        with self.assertRaisesRegex(r.SafetyError, 'unexpected tag set'):
            r.expected_catalog_fingerprint(fingerprint, PACKAGE, digest, expected_tags=('different',))
        expected = r.expected_catalog_fingerprint(fingerprint, PACKAGE, digest, expected_tags=('v1.0.0',))
        self.assertNotIn(digest, [row[1] for row in json.loads(expected)])

    def test_shared_old_root_uses_exact_tag_deletion_and_preserves_version(self):
        old = self.registry.roots[0]
        latest = self.registry.roots[-1]
        nested = manifest('nested-index', [self.registry.manifests[PACKAGE][latest], self.registry.manifests[PACKAGE][old]])
        self.registry.manifests[PACKAGE][nested.digest] = nested
        self.registry.versions.append(r.Version(PACKAGE, nested.digest, ('v1.0.5',), '2026-10-15T00:00:00Z', INDEX))
        self.apply()
        self.assertTrue(any(call == ('tag', PACKAGE, 'v1.0.0') for call in self.registry.calls))
        self.assertIn(old, {row.digest for row in self.registry.versions})
        self.assertFalse(next(row.tags for row in self.registry.versions if row.digest == old))

    def test_shared_root_untag_permission_failure_restores_immutability(self):
        old = self.registry.roots[0]
        nested = manifest('nested-index', [self.registry.manifests[PACKAGE][self.registry.roots[-1]], self.registry.manifests[PACKAGE][old]])
        self.registry.manifests[PACKAGE][nested.digest] = nested
        self.registry.versions.append(r.Version(PACKAGE, nested.digest, ('v1.0.5',), '2026-10-15T00:00:00Z', INDEX))
        self.registry.fail_tag = True
        with self.assertRaises(r.HTTPFailure):
            self.apply()
        self.assertTrue(self.registry.repo['dockerConfig']['immutableTags'])

    def test_interrupt_during_delete_restores_before_propagating(self):
        def interrupt(*args, **kwargs):
            raise KeyboardInterrupt()
        self.registry.delete_version = interrupt
        with self.assertRaises(KeyboardInterrupt):
            self.apply()
        self.assertTrue(self.registry.repo['dockerConfig']['immutableTags'])
        self.assertEqual(self.registry.calls[-1], ('immutable', True))

    def test_scanning_policy_drift_is_never_overwritten_during_restoration(self):
        original = self.registry.delete_version
        def change(package, digest, force=False):
            operation = original(package, digest, force)
            self.registry.repo['vulnerabilityScanningConfig']['enablementConfig'] = 'INHERITED'
            return operation
        self.registry.delete_version = change
        with self.assertRaisesRegex(r.SafetyError, 'CRITICAL'):
            self.apply()
        self.assertEqual(self.registry.repo['vulnerabilityScanningConfig']['enablementConfig'], 'INHERITED')
        self.assertTrue(self.registry.repo['dockerConfig']['immutableTags'])

    def test_planning_deadline_prevents_any_policy_mutation(self):
        with patch.object(r, 'RUN_SECONDS', 0):
            with self.assertRaisesRegex(r.SafetyError, 'deadline'):
                self.apply()
        self.assertFalse(self.registry.calls)


    def test_independent_catalog_endpoints_may_lag_only_in_exact_owned_readback(self):
        original = self.registry.delete_version
        original_catalog = self.registry.catalog
        transient = []
        def delete(package, digest, force=False):
            before = original_catalog()[1]
            result = original(package, digest, force)
            if force:
                after = original_catalog()[1]
                transient.append(r.CatalogMismatch(before, r.catalog_tag_state(after)))
            return result
        def catalog():
            if transient:
                raise transient.pop(0)
            return original_catalog()
        self.registry.delete_version, self.registry.catalog = delete, catalog
        self.apply()
        self.assertTrue(self.registry.repo['dockerConfig']['immutableTags'])

    def test_unplanned_tag_endpoint_drift_never_counts_as_expected_lag(self):
        original = self.registry.delete_version
        original_catalog = self.registry.catalog
        transient = []
        def delete(package, digest, force=False):
            before = original_catalog()[1]
            result = original(package, digest, force)
            state = json.loads(r.catalog_tag_state(before))
            state[PACKAGE]['unexpected-push'] = digest
            transient.append(r.CatalogMismatch(before, r.canonical(state)))
            return result
        def catalog():
            if transient:
                raise transient.pop(0)
            return original_catalog()
        self.registry.delete_version, self.registry.catalog = delete, catalog
        with self.assertRaisesRegex(r.SafetyError, 'Unexpected registry catalog drift'):
            self.apply()
        self.assertEqual(sum(call[0] == 'version' for call in self.registry.calls), 1)
        self.assertTrue(self.registry.repo['dockerConfig']['immutableTags'])


class LeaseKube:
    def __init__(self, holder='', expired=False):
        self.lease = {'apiVersion': 'coordination.k8s.io/v1', 'kind': 'Lease',
                      'metadata': {'name': 'registry-retention', 'namespace': 'registry-cleanup', 'uid': 'lease-uid', 'resourceVersion': '1'},
                      'spec': {'holderIdentity': holder, 'leaseDurationSeconds': 120,
                               'renewTime': r.isotime(r.utcnow() - timedelta(seconds=180 if expired else 0))}}
        self.cron = None
        self.puts = 0
        self.forbid = False

    def get_lease(self, namespace, name):
        if self.forbid:
            raise r.HTTPFailure(403, 'PERMISSION_DENIED')
        return copy.deepcopy(self.lease)

    def get_cleanup_cronjob(self, namespace, name):
        return copy.deepcopy(self.cron)

    def put_lease(self, namespace, name, obj):
        if obj['metadata']['resourceVersion'] != self.lease['metadata']['resourceVersion']:
            raise r.HTTPFailure(409, 'CONFLICT')
        self.puts += 1
        self.lease = copy.deepcopy(obj)
        self.lease['metadata']['resourceVersion'] = str(self.puts + 1)
        return copy.deepcopy(self.lease)


class LeaseTests(unittest.TestCase):
    def test_acquire_renew_check_release_uses_resource_version(self):
        kube = LeaseKube()
        with r.RegistryLease(kube) as lock:
            self.assertEqual(kube.lease['spec']['holderIdentity'], lock.holder)
            lock.check()
            obj = lock.read()
            lock.update(obj)
            with self.assertRaises(r.HTTPFailure):
                lock.update(obj)
        self.assertEqual(kube.lease['spec']['holderIdentity'], '')
        self.assertEqual(kube.puts, 3)

    def test_live_foreign_holder_refuses_expired_holder_can_be_replaced(self):
        kube = LeaseKube('another')
        with self.assertRaisesRegex(r.SafetyError, 'locked by another'):
            with r.RegistryLease(kube):
                pass
        self.assertEqual(kube.puts, 0)
        kube = LeaseKube('another', expired=True)
        with r.RegistryLease(kube):
            pass
        self.assertEqual(kube.puts, 2)

    def test_release_never_clears_another_holder_and_check_fails(self):
        kube = LeaseKube()
        with r.RegistryLease(kube) as lock:
            kube.lease['spec']['holderIdentity'] = 'replacement'
            with self.assertRaisesRegex(r.SafetyError, 'ownership lost'):
                lock.check()
        self.assertEqual(kube.lease['spec']['holderIdentity'], 'replacement')

    def test_missing_lease_only_allowed_if_cleanup_cron_confirmed_absent(self):
        kube = LeaseKube()
        kube.lease = None
        with self.assertRaises(r.SafetyError):
            with r.RegistryLease(kube):
                pass
        with r.RegistryLease(kube, allow_missing=True) as lock:
            lock.check()
        kube.cron = {'kind': 'CronJob'}
        with self.assertRaisesRegex(r.SafetyError, 'CronJob exists'):
            with r.RegistryLease(kube, allow_missing=True):
                pass
        kube.forbid = True
        with self.assertRaises(r.HTTPFailure):
            with r.RegistryLease(kube, allow_missing=True):
                pass

    def test_new_install_during_preinstall_operation_forces_retry(self):
        kube = LeaseKube()
        saved = kube.lease
        kube.lease = None
        with r.RegistryLease(kube, allow_missing=True) as lock:
            kube.lease = saved
            with self.assertRaisesRegex(r.SafetyError, 'installed during'):
                lock.check()

    def test_injected_command_runner_is_used_without_subprocess(self):
        calls = []
        def runner(argv, data=None):
            calls.append((argv, data))
            return SimpleNamespace(returncode=0, stdout='', stderr='')
        with patch.object(r.subprocess, 'run', side_effect=AssertionError('must not execute subprocess')):
            with r.registry_lock(r.CONTEXT, allow_missing=True, command_runner=runner) as lock:
                lock.check()
        self.assertEqual(len(calls), 4)
        self.assertTrue(all('--ignore-not-found' in call[0] for call in calls))


    def test_no_io_health_fails_for_expiry_and_known_renewal_error(self):
        kube = LeaseKube()
        with r.RegistryLease(kube) as lock:
            with patch.object(kube, 'get_lease', side_effect=AssertionError('must not perform I/O')):
                lock.check_health()
                lock.confirmed_until = 0
                with self.assertRaisesRegex(r.SafetyError, 'ownership evidence'):
                    lock.check_health()
                lock.confirmed_until = r.time.monotonic() + 60
                lock.failure = r.SafetyError('failure')
                with self.assertRaisesRegex(r.SafetyError, 'renewal failed'):
                    lock.check_health()


class TransportAndCLITests(unittest.TestCase):
    def test_http_does_not_send_credentials_to_another_origin(self):
        http = r.HTTP({'https://' + r.HOST}, token=lambda: 'secret')
        with patch.object(http.opener, 'open', side_effect=AssertionError('must not contact endpoint')):
            with self.assertRaisesRegex(r.SafetyError, 'Untrusted'):
                http.request('GET', 'https://attacker.example/path')

    def test_redirect_is_refused(self):
        with self.assertRaisesRegex(r.SafetyError, 'redirect refused'):
            r.NoRedirect().redirect_request(None, None, 302, None, None, 'https://attacker.example')

    def test_cli_scope_and_apply_gate(self):
        args = r.arguments([])
        self.assertFalse(args.apply)
        self.assertIn('registry-cleanup', args.namespaces)
        self.assertIn('registry-retention', args.packages)
        for argv in (['--project', 'other'], ['--cluster', 'other'], ['--context', 'other'], ['--keep', '4'],
                     ['--packages', 'other'], ['--namespaces', 'public'], ['--apply']):
            with self.subTest(argv=argv), self.assertRaises(r.SafetyError):
                r.arguments(argv)
        self.assertTrue(r.arguments(['--apply', '--allow-immutability-change']).apply)

    def test_catalog_reconciles_image_and_tag_endpoints(self):
        versions, graph, roots = dataset(1)
        catalog = [{'name': r.RESOURCE + '/dockerImages/' + row.package + '@' + row.digest,
                    'uri': r.PREFIX + row.package + '@' + row.digest, 'tags': list(row.tags),
                    'uploadTime': row.created, 'mediaType': row.media_type} for row in versions]
        registry = r.Registry(lambda: 'test-token')
        def items(path, key):
            if key == 'dockerImages':
                return catalog
            if '/packages/' + PACKAGE + '/' in path:
                return [{'name': r.RESOURCE + '/packages/' + PACKAGE + '/tags/v1.0.0',
                         'version': r.RESOURCE + '/packages/' + PACKAGE + '/versions/' + roots[0]}]
            return []
        registry.list_items = items
        observed, _ = registry.catalog()
        self.assertEqual(set(observed), set(versions))
        catalog[0]['tags'] = ['unexpected']
        with self.assertRaisesRegex(r.SafetyError, 'catalogs disagree'):
            registry.catalog()


    def test_kubernetes_list_normalization_allows_omitted_item_kind(self):
        rows = r.Kubernetes.normalize_objects('pods', [{'metadata': {'name': 'a'}}])
        self.assertEqual(rows[0]['kind'], 'Pod')
        with self.assertRaises(r.SafetyError):
            r.Kubernetes.normalize_objects('pods', [{'kind': 'Deployment'}])

    def test_absent_worker_does_not_query_missing_tags_endpoint(self):
        registry = r.Registry(lambda: 'test-token')
        calls = []
        def items(path, key):
            calls.append((path, key))
            return []
        registry.list_items = items
        self.assertEqual(registry.catalog()[0], ())
        self.assertEqual(len(calls), 1)

    def test_planner_deletion_bound_is_enforced(self):
        versions, graph, _ = dataset()
        with patch.object(r, 'MAX_DELETIONS', 1):
            with self.assertRaisesRegex(r.SafetyError, 'deletion bound'):
                plan(versions, graph)


    def test_manifest_reads_use_bounded_parallelism(self):
        registry = r.Registry(lambda: 'test-token')
        raw, versions = {}, []
        for index in range(12):
            digest, data, media = encoded_manifest('parallel-' + str(index))
            raw[digest] = data
            versions.append(r.Version(PACKAGE, digest, (), '2026-10-01T00:00:00Z', media))
        mutex = threading.Lock()
        active, peak = [0], [0]
        def request(method, url, **kwargs):
            with mutex:
                active[0] += 1
                peak[0] = max(peak[0], active[0])
            try:
                time.sleep(0.003)
                return raw[url.rsplit('/', 1)[1]]
            finally:
                with mutex:
                    active[0] -= 1
        registry.oci.request = request
        with patch.object(r, 'READ_WORKERS', 3):
            graph = registry.graph(versions, (PACKAGE,))
        self.assertEqual(len(graph[PACKAGE]), 12)
        self.assertGreater(peak[0], 1)
        self.assertLessEqual(peak[0], 3)

    def test_local_command_failure_never_echoes_stderr_or_token(self):
        secret = 'SENTINEL-PRIVATE-TOKEN'
        def runner(argv, data=None):
            return SimpleNamespace(returncode=1, stdout='', stderr=secret)
        with self.assertRaises(r.SafetyError) as caught:
            r.command_json(['test'], runner=runner)
        self.assertNotIn(secret, str(caught.exception))


class ReadCancellationTests(unittest.TestCase):
    def test_termination_during_submission_cancels_queue_and_next_pages(self):
        original_executor = r.ThreadPoolExecutor
        started = threading.Event()
        release = threading.Event()
        mutex = threading.Lock()
        calls, flags = [], []
        submitted = [0]

        def paginated(value):
            with mutex:
                flags.append(r._READ_BATCH.cancelled)
                if len(flags) == 2:
                    started.set()
            for page in range(3):
                r.read_guard()
                with mutex:
                    calls.append((value, page))
                if page == 0:
                    self.assertTrue(release.wait(2), 'running read was not released')

        class InterruptedSubmission(original_executor):
            def submit(self, *args, **kwargs):
                future = super().submit(*args, **kwargs)
                submitted[0] += 1
                if submitted[0] == 40:
                    # Reproduce a SIGTERM handler raising after requests were
                    # queued but before the map/result iterator was created.
                    self.assert_started()
                    raise r.SafetyError('simulated SIGTERM during submission')
                return future

            def assert_started(self):
                if not started.wait(2):
                    raise AssertionError('two reads did not start')

        def finish_inflight():
            if started.wait(2):
                # Cancellation must be published before shutdown waits for the
                # two active reads. Queued requests must never enter their body.
                flags[0].wait(2)
            release.set()

        finisher = threading.Thread(target=finish_inflight)
        finisher.start()
        try:
            with patch.object(r, 'READ_WORKERS', 2), patch.object(r, 'ThreadPoolExecutor', InterruptedSubmission):
                with self.assertRaisesRegex(r.SafetyError, 'SIGTERM'):
                    with r.parallel_reads(paginated, range(40), 'test-cancel-submit') as results:
                        list(results)
        finally:
            release.set()
            finisher.join(3)
        self.assertFalse(finisher.is_alive())
        self.assertEqual(submitted[0], 40)
        self.assertEqual(len(calls), 2)
        self.assertTrue(all(page == 0 for _, page in calls))
        # A fresh batch has a fresh flag and works after the prior cancellation.
        with r.parallel_reads(lambda value: value + 1, [1, 2], 'test-reset') as results:
            self.assertEqual(list(results), [2, 3])

    def test_first_worker_error_cancels_queued_requests_and_running_pagination(self):
        both_started = threading.Event()
        release = threading.Event()
        mutex = threading.Lock()
        calls, flags = [], []

        def paginated(value):
            with mutex:
                calls.append((value, 0))
                flags.append(r._READ_BATCH.cancelled)
                if len(flags) == 2:
                    both_started.set()
            if value == 1:
                self.assertTrue(both_started.wait(2))
                raise r.SafetyError('controlled first read failure')
            self.assertTrue(release.wait(2))
            r.read_guard()
            calls.append((value, 1))

        def finish_inflight():
            if both_started.wait(2):
                flags[0].wait(2)
            release.set()

        finisher = threading.Thread(target=finish_inflight)
        finisher.start()
        try:
            with patch.object(r, 'READ_WORKERS', 2):
                with self.assertRaises(r.SafetyError):
                    with r.parallel_reads(paginated, range(40), 'test-cancel-worker') as results:
                        list(results)
        finally:
            release.set()
            finisher.join(3)
        self.assertFalse(finisher.is_alive())
        self.assertEqual(sorted(calls), [(0, 0), (1, 0)])

    def test_token_waiters_do_not_start_a_fresh_auth_request_after_cancellation(self):
        token = r.AccessToken(in_cluster=True)
        cancelled = threading.Event()
        cancelled.set()
        r._READ_BATCH.cancelled = cancelled
        try:
            with patch.object(token.metadata, 'json', side_effect=AssertionError('must not fetch another token')):
                with self.assertRaisesRegex(r.SafetyError, 'cancelled'):
                    token()
        finally:
            r._READ_BATCH.cancelled = None
        # Restoration runs outside read batches and can still obtain a token.
        with patch.object(token.metadata, 'json', return_value={'access_token': 'memory-only', 'expires_in': 3600}):
            self.assertEqual(token(), 'memory-only')


if __name__ == '__main__':
    unittest.main()

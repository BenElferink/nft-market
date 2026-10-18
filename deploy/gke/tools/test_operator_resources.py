"""Offline resource profile and pinned manifest transformation checks."""
import copy
import json
import tempfile
import unittest
from pathlib import Path

import operator_resources as profiles


def barman_fixture():
    return {'apiVersion': 'v1', 'kind': 'List', 'items': [
        {'apiVersion': 'v1', 'kind': 'Service', 'metadata': {'name': 'barman-cloud', 'namespace': 'cnpg-system'}},
        {'apiVersion': 'apps/v1', 'kind': 'Deployment', 'metadata': {'name': 'barman-cloud', 'namespace': 'cnpg-system'},
         'spec': {'template': {'spec': {'containers': [{'name': 'barman-cloud', 'image': 'pinned-image',
                   'resources': {'requests': {'cpu': '10m'}, 'limits': {'memory': '128Mi'}}}]}}}}]}


def live_barman_fixture(profile=None):
    profile = profiles.load_profile() if profile is None else profile
    deployment = profiles.barman_manifest(barman_fixture(), profile)['items'][1]
    deployment['metadata'].update(uid='barman-uid', resourceVersion='12')
    return deployment


class ResourceProfileTests(unittest.TestCase):
    def setUp(self):
        self.baseline = profiles.load_profile(profiles.BASELINE_PATH)

    def test_explicit_baseline_preserves_all_four_original_admitted_resources_without_cpu_memory_caps(self):
        self.assertEqual(set(self.baseline['resources']), set(profiles.COMPONENTS))
        for resources in self.baseline['resources'].values():
            self.assertEqual(resources, {'requests': {'cpu': '500m', 'memory': '2Gi', 'ephemeral-storage': '1Gi'},
                                         'limits': {'ephemeral-storage': '1Gi'}})

    def test_default_production_profile_preserves_cert_manager_and_reduces_only_barman_controller(self):
        profile = profiles.load_profile()
        self.assertEqual(profile, profiles.load_profile(profiles.DEFAULT_PATH))
        self.assertEqual(profile['name'], 'production')
        self.assertEqual(set(profile['resources']), set(profiles.COMPONENTS))
        for component in profiles.COMPONENTS:
            with self.subTest(component=component):
                cpu, memory = ('100m', '256Mi') if component == 'barmanCloud' else ('250m', '512Mi')
                self.assertEqual(profile['resources'][component], {
                    'requests': {'cpu': cpu, 'memory': memory, 'ephemeral-storage': '1Gi'},
                    'limits': {'ephemeral-storage': '1Gi'}})
        values = profiles.helm_values(profile)
        self.assertEqual(values['resources'], profile['resources']['certManagerController'])
        self.assertEqual(values['cainjector']['resources'], profile['resources']['certManagerCainjector'])
        self.assertEqual(values['webhook']['resources'], profile['resources']['certManagerWebhook'])
        rendered = profiles.barman_manifest(barman_fixture(), profile)
        self.assertEqual(rendered['items'][1]['spec']['template']['spec']['containers'][0]['resources'],
                         profile['resources']['barmanCloud'])
        self.assertEqual(profiles.barman_resource_patch(live_barman_fixture(self.baseline), profile)[-1]['value'],
                         profile['resources']['barmanCloud'])

    def test_explicit_profile_changes_each_component_independently_and_is_not_mutated(self):
        profile = copy.deepcopy(self.baseline)
        profile['name'] = 'reviewed-profile'
        for i, component in enumerate(profiles.COMPONENTS, 1):
            profile['resources'][component]['requests']['cpu'] = str(i * 100) + 'm'
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'reviewed.json'
            path.write_text(json.dumps(profile))
            loaded = profiles.load_profile(path)
        values = profiles.helm_values(loaded)
        self.assertEqual([values['resources']['requests']['cpu'], values['cainjector']['resources']['requests']['cpu'],
                          values['webhook']['resources']['requests']['cpu']], ['100m', '200m', '300m'])
        source = barman_fixture()
        transformed = profiles.barman_manifest(source, loaded)
        self.assertEqual(transformed['items'][1]['spec']['template']['spec']['containers'][0]['resources']['requests']['cpu'], '400m')
        self.assertEqual(source, barman_fixture())
        self.assertEqual(transformed['items'][0], source['items'][0])
        self.assertEqual(loaded, profile)

    def test_missing_extra_or_incomplete_component_is_rejected(self):
        variants = [None, {}, self.baseline | {'version': True}, self.baseline | {'version': 2},
                    self.baseline | {'name': '../escape'}, self.baseline | {'ignored': True}]
        for replacement in [{}, {'unknown': {}}, {key: value for key, value in self.baseline['resources'].items() if key != 'barmanCloud'}]:
            variants.append(self.baseline | {'resources': replacement})
        for replacement in [{}, {'requests': {}}, {'requests': {'cpu': '10m', 'memory': '1Gi'}},
                            {'requests': self.baseline['resources']['barmanCloud']['requests'], 'startupProbe': {}},
                            {'requests': self.baseline['resources']['barmanCloud']['requests'], 'limits': {}}]:
            variants.append(self.baseline | {'resources': self.baseline['resources'] | {'barmanCloud': replacement}})
        for profile in variants:
            with self.subTest(profile=profile), self.assertRaises(ValueError):
                profiles.validate_profile(profile)

    def test_quantity_validation_rejects_zero_negative_non_string_and_wrong_units(self):
        for resource, bad_values in {'cpu': ['0', '-1', '0m', '0.5m', '0.0001', '500Mi', '1e3', 1, True, None],
                                     'memory': ['0Mi', '-1Gi', '500m', 'NaN', {}, '1Pi'],
                                     'ephemeral-storage': ['0', '1e6', '1Gi;execute']}.items():
            for value in bad_values:
                profile = copy.deepcopy(self.baseline)
                profile['resources']['barmanCloud']['requests'][resource] = value
                with self.subTest(resource=resource, value=value), self.assertRaises(ValueError):
                    profiles.validate_profile(profile)

    def test_limits_must_match_supported_requests_and_ephemeral_must_equal(self):
        for limits in [{'cpu': '499m'}, {'memory': '2047Mi'}, {'ephemeral-storage': '512Mi'},
                       {'ephemeral-storage': '2Gi'}, {'gpu': '1'}, None]:
            profile = copy.deepcopy(self.baseline)
            profile['resources']['barmanCloud']['limits'] = limits
            with self.subTest(limits=limits), self.assertRaises(ValueError):
                profiles.validate_profile(profile)
        profile['resources']['barmanCloud']['limits'] = {'cpu': '1', 'memory': '2048Mi', 'ephemeral-storage': '1024Mi'}
        self.assertEqual(profiles.validate_profile(profile), profile)

    def test_supported_equivalent_quantities_compare_correctly(self):
        for value, resource, expected in [('0.5', 'cpu', '0.5'), ('500m', 'cpu', '0.5'),
                                           ('2Gi', 'memory', '2147483648'), ('2048Mi', 'memory', '2147483648'),
                                           ('1.5G', 'ephemeral-storage', '1500000000')]:
            with self.subTest(value=value):
                self.assertEqual(profiles.quantity(value, resource), profiles.Decimal(expected))

    def test_missing_invalid_json_and_duplicate_keys_fail_closed(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'profile.json'
            with self.assertRaisesRegex(ValueError, 'Cannot read'):
                profiles.load_profile(path)
            for source in ['[', '{"version":1,"version":1}', '{"resources":{"barmanCloud":{},"barmanCloud":{}}}']:
                path.write_text(source)
                with self.subTest(source=source), self.assertRaises(ValueError):
                    profiles.load_profile(path)

    def test_manifest_shape_changes_fail_closed(self):
        variants = [None, {}, {'kind': 'List', 'items': []}]
        for namespace, name, container in [('foreign', 'barman-cloud', 'barman-cloud'),
                                            ('cnpg-system', 'other', 'barman-cloud'),
                                            ('cnpg-system', 'barman-cloud', 'manager')]:
            manifest = barman_fixture()
            manifest['items'][1]['metadata'].update(namespace=namespace, name=name)
            manifest['items'][1]['spec']['template']['spec']['containers'][0]['name'] = container
            variants.append(manifest)
        duplicate = barman_fixture()
        duplicate['items'].append(copy.deepcopy(duplicate['items'][1]))
        variants.append(duplicate)
        sidecar = barman_fixture()
        sidecar['items'][1]['spec']['template']['spec']['containers'].append({'name': 'sidecar'})
        variants.append(sidecar)
        for manifest in variants:
            with self.subTest(manifest=manifest), self.assertRaises(ValueError):
                profiles.barman_manifest(manifest, self.baseline)

    def test_client_rendered_concatenated_json_documents_are_normalized(self):
        fixture=barman_fixture()
        stream='\n'.join(json.dumps(item,indent=2) for item in fixture['items'])+'\n'
        self.assertEqual(profiles.parse_manifest(stream),fixture)
        self.assertEqual(profiles.parse_manifest(json.dumps(fixture)),fixture)
        transformed=profiles.barman_manifest(profiles.parse_manifest(stream),self.baseline)
        self.assertEqual(transformed['items'][1]['spec']['template']['spec']['containers'][0]['resources'],self.baseline['resources']['barmanCloud'])
        for invalid in ['[1]', '{} junk', '{']:
            with self.subTest(invalid=invalid),self.assertRaises(ValueError):
                profiles.parse_manifest(invalid)

    def test_barman_reconciliation_removes_caps_owned_by_other_managers(self):
        deployment = live_barman_fixture(self.baseline)
        container = deployment['spec']['template']['spec']['containers'][0]
        container['resources']['limits'].update(cpu='1', memory='4Gi')
        container['env'] = [{'name': 'RETAIN', 'value': 'unchanged'}]
        deployment['metadata']['managedFields'] = [{'manager': 'kubectl-patch', 'operation': 'Update'}]
        original = copy.deepcopy(deployment)
        patch = profiles.barman_resource_patch(deployment, self.baseline)
        self.assertEqual(patch[:3], [
            {'op': 'test', 'path': '/metadata/uid', 'value': 'barman-uid'},
            {'op': 'test', 'path': '/metadata/resourceVersion', 'value': '12'},
            {'op': 'test', 'path': '/spec/template/spec/containers/0/name', 'value': 'barman-cloud'}])
        self.assertEqual(patch[3:], [{'op': 'add', 'path': '/spec/template/spec/containers/0/resources',
                                      'value': self.baseline['resources']['barmanCloud']}])
        self.assertNotIn('cpu', patch[-1]['value']['limits'])
        self.assertNotIn('memory', patch[-1]['value']['limits'])
        self.assertEqual(deployment, original)

    def test_barman_reconciliation_accepts_fresh_absent_resources_and_skips_exact_match(self):
        deployment = live_barman_fixture(self.baseline)
        self.assertEqual(profiles.barman_resource_patch(deployment, self.baseline), [])
        del deployment['spec']['template']['spec']['containers'][0]['resources']
        patch = profiles.barman_resource_patch(deployment, self.baseline)
        self.assertEqual(patch[-1]['op'], 'add')
        self.assertEqual(patch[-1]['value'], self.baseline['resources']['barmanCloud'])
        patch[-1]['value']['requests']['cpu'] = '900m'
        self.assertEqual(self.baseline['resources']['barmanCloud']['requests']['cpu'], '500m')

    def test_barman_reconciliation_fails_closed_on_ambiguous_identity_or_shape(self):
        variants = [None, {}]
        for field, value in [('name', 'other'), ('namespace', 'other'), ('uid', ''),
                             ('uid', None), ('resourceVersion', ''), ('resourceVersion', 12)]:
            deployment = live_barman_fixture()
            deployment['metadata'][field] = value
            variants.append(deployment)
        for containers in [[], [{'name': 'other'}], [{'name': 'barman-cloud'}, {'name': 'sidecar'}]]:
            deployment = live_barman_fixture()
            deployment['spec']['template']['spec']['containers'] = containers
            variants.append(deployment)
        for deployment in variants:
            with self.subTest(deployment=deployment), self.assertRaises(ValueError):
                profiles.barman_resource_patch(deployment, self.baseline)


if __name__ == '__main__':
    unittest.main()

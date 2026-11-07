#!/usr/bin/env python3
"""One attended GitHub configuration pass; no provider requests or deploy calls."""
import argparse
import copy
import datetime as dt
import hmac
import importlib.util
import json
import os
from pathlib import Path
import re
import sys
import time

SPEC = importlib.util.spec_from_file_location('render_delivery', Path(__file__).with_name('render-delivery.py'))
d = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(d)
SID = 'srv-dbj2g18473hc73b07vr0'
BASE = '/services/' + SID
ADMISSION = Path(__file__).resolve().parents[1] / 'deploy/render-provider-config-admission.json'
ENDPOINTS = {
    'utxorpc': 'https://cardano-mainnet.utxorpc-m1.demeter.run',
    'ogmios': 'wss://cardano-mainnet-v7.ogmios-m1.dmtr.host',
    'kupo': 'https://cardano-mainnet-v2.kupo-m1.dmtr.host',
}
KEYS = ('UTXORPC_URL', 'UTXORPC_API_KEY', 'OGMIOS_URL', 'OGMIOS_API_KEY',
        'KUPO_URL', 'KUPO_API_KEY', 'UTXORPC_KEY_HEADER',
        'EVIDENCE_ARCHIVE_ENABLED', 'EVIDENCE_ARCHIVE_EVICTION_ENABLED')
ARCHIVE_SETTINGS = {'EVIDENCE_ARCHIVE_ENABLED': 'true', 'EVIDENCE_ARCHIVE_EVICTION_ENABLED': 'false'}
SECRET_KEYS = {'UTXORPC_API_KEY', 'OGMIOS_API_KEY', 'KUPO_API_KEY'}
require = d.require


def credentials(raw):
    require(isinstance(raw, str) and len(raw.encode()) <= 32768, 'credential_size')
    value = d.strict_json(raw)
    require(isinstance(value, dict) and set(value) == set(ENDPOINTS), 'credential_contract')
    result = {}
    for provider, url in ENDPOINTS.items():
        item = value[provider]
        require(isinstance(item, dict) and set(item) == {'url', 'key', 'keyHeader'}, 'credential_fields')
        require(item['url'] == url and item['keyHeader'] == 'dmtr-api-key', 'credential_endpoint')
        key = item['key']
        require(isinstance(key, str) and 1 <= len(key) <= 8192
                and all(33 <= ord(c) <= 126 for c in key), 'credential_key')
        result[provider.upper() + '_URL'] = url
        result[provider.upper() + '_API_KEY'] = key
    result['UTXORPC_KEY_HEADER'] = 'dmtr-api-key'
    result.update(ARCHIVE_SETTINGS)
    return result


def admission(value, now):
    require(isinstance(value, dict) and set(value) == {
        'schemaVersion', 'executionApproved', 'serviceId', 'workspaceId', 'environmentId',
        'image', 'platform', 'deployId', 'expiresAt'}, 'admission_contract')
    require(type(value['schemaVersion']) is int and value['schemaVersion'] == 1, 'admission_version')
    require(value['executionApproved'] is True, 'admission_dormant')
    require(value['serviceId'] == SID and value['workspaceId'] == d.WORKSPACE
            and value['environmentId'] == d.ENVIRONMENT, 'admission_target')
    require(isinstance(value['image'], str) and re.fullmatch(re.escape(d.IMAGE) + r'@sha256:[a-f0-9]{64}', value['image']), 'admission_image')
    require(isinstance(value['platform'], str) and re.fullmatch(r'sha256:[a-f0-9]{64}', value['platform']), 'admission_platform')
    require(isinstance(value['deployId'], str) and re.fullmatch(r'dep-[a-z0-9]{20}', value['deployId']), 'admission_deploy')
    expiry = d.timestamp(value['expiresAt'])
    require(dt.timedelta(minutes=10) <= expiry - now <= dt.timedelta(hours=24), 'admission_expiry')
    return value


def trusted_dispatch(env):
    require(env.get('GITHUB_ACTIONS') == 'true'
            and env.get('GITHUB_WORKFLOW_REF') == 'BenElferink/nft-market/.github/workflows/render-provider-config.yml@refs/heads/main'
            and env.get('GITHUB_REPOSITORY') == d.REPOSITORY
            and env.get('GITHUB_EVENT_NAME') == 'workflow_dispatch'
            and env.get('GITHUB_REF') == 'refs/heads/main'
            and env.get('GITHUB_RUN_ATTEMPT') == '1', 'github_context')
    source = env.get('GITHUB_SHA', '')
    require(re.fullmatch(r'[a-f0-9]{40}', source) and re.fullmatch(r'[0-9]+', env.get('GITHUB_RUN_ID', '')), 'github_identity')
    return source


class ReadOnlyState(d.Delivery):
    """Reuse the delivery admission checks, never its mutation methods."""
    def __init__(self, api):
        self.api = api


class Configure:
    def __init__(self, approved, desired, directory, source, api, clock=d.utcnow, monotonic=time.monotonic):
        self.approved, self.desired, self.source = approved, desired, source
        self.api, self.clock, self.monotonic = api, clock, monotonic
        self.started = monotonic()
        self.root = Path(directory)
        self.root.mkdir(mode=0o700, parents=False, exist_ok=False)
        self.completed, self.pending = [], None
        self.phase = 'admission'

    def receipt(self, name, value):
        # Only fixed categories, environment names and public immutable identities.
        d.write_receipt(self.root / (name + '.json'), {
            'source': self.source, 'serviceId': SID, 'at': self.clock().isoformat(), **value})

    def bounded(self):
        require(self.monotonic() - self.started < 480, 'controller_timeout')
        require(self.clock() < d.timestamp(self.approved['expiresAt']), 'admission_expired')

    def read(self, path):
        self.bounded()
        return self.api('GET', path)

    def snapshot(self):
        captured = {}
        allowed = {BASE, BASE + '/env-vars?limit=100', BASE + '/secret-files?limit=100',
                   BASE + '/jobs?limit=100', '/env-groups?ownerId=' + d.WORKSPACE + '&limit=100'}
        def get(method, path, body=None):
            require(method == 'GET' and body is None and path in allowed, 'read_only_admission')
            raw = self.read(path)
            captured[path] = copy.deepcopy(raw)
            clean = copy.deepcopy(raw)
            # Delivery hashes its aggregate state. Do not feed provider keys into
            # that digest; full values are compared only in memory below.
            if path == BASE + '/env-vars?limit=100':
                for row in clean:
                    if row['envVar']['key'] in SECRET_KEYS:
                        row['envVar']['value'] = '<provider-key-redacted>'
            return clean
        checker = ReadOnlyState(get)
        checker.state('broker', self.approved['image'])
        env = {}
        for row in captured[BASE + '/env-vars?limit=100']:
            key, value = row['envVar']['key'], row['envVar']['value']
            require(isinstance(key, str) and isinstance(value, str), 'env_shape')
            env[key] = value
        service = captured[BASE]
        service.pop('updatedAt', None)  # Environment edits can update this timestamp.
        files = {r['secretFile']['name']: r['secretFile']['content'] for r in captured[BASE + '/secret-files?limit=100']}
        # No deployment/event is intentionally initiated. Any new event is
        # ambiguous, including an automatic deployment caused by an env write.
        events = self.read(BASE + '/events?limit=100')
        require(isinstance(events, list) and len(events) < 100, 'event_limit')
        event_ids = []
        for row in events:
            event = row['event']
            require(event['serviceId'] == SID and isinstance(event['id'], str), 'event_identity')
            event_ids.append(event['id'])
        require(len(event_ids) == len(set(event_ids)), 'event_duplicate')
        def deploy_get(method, path, body=None):
            require(method == 'GET' and body is None and path in (
                BASE + '/deploys?limit=1', BASE + '/deploys/' + self.approved['deployId']), 'deploy_read_only')
            return self.read(path)
        live = ReadOnlyState(deploy_get).latest('broker', self.approved['image'],
                    self.approved['deployId'], self.approved['platform'])
        require(live['status'] == 'live', 'deploy_changed')
        return {'service': service, 'env': env, 'files': files, 'events': sorted(event_ids)}

    def run(self, revision_guard):
        try:
            admission(self.approved, self.clock())
            require(set(self.desired) == set(KEYS), 'desired_fields')
            require(all(self.desired[key] == value for key, value in ARCHIVE_SETTINGS.items()), 'archive_settings')
            self.phase = 'before'
            expected = self.snapshot()
            for key in KEYS:
                old = expected['env'].get(key, '')
                require(not old or hmac.compare_digest(old.encode(), self.desired[key].encode()), 'existing_value_conflict')
            revision_guard()
            self.receipt('prepared', {'image': self.approved['image'], 'deployId': self.approved['deployId'],
                                     'fields': list(KEYS), 'executionApproved': True})
            for key in KEYS:
                self.phase = 'pre_write'
                require(self.snapshot() == expected, 'configuration_drift')
                if expected['env'].get(key) == self.desired[key]:
                    continue
                self.bounded()
                self.pending = key
                self.phase = 'put'
                self.receipt(key + '-intent', {'field': key, 'mayHaveApplied': True})
                result = self.api('PUT', BASE + '/env-vars/' + key, {'value': self.desired[key]})
                require(isinstance(result, dict) and result.get('key') == key
                        and isinstance(result.get('value'), str)
                        and hmac.compare_digest(result['value'].encode(), self.desired[key].encode()), 'write_response')
                self.phase = 'readback'
                expected['env'][key] = self.desired[key]
                require(self.snapshot() == expected, 'write_readback')
                self.completed.append(key)
                self.pending = None
                self.receipt(key + '-verified', {'field': key, 'readbackVerified': True})
            self.phase = 'final'
            require(self.snapshot() == expected, 'final_drift')
            self.receipt('complete', {'completedFields': self.completed, 'configurationReadbackVerified': True,
                'sameDeployObserved': True, 'noDeployRequestIssued': True,
                'apiSaveOnlySemanticsProven': False, 'providerQualificationVerified': False,
                'runtimeConfigurationActiveVerified': False, 'tradingEnabled': False})
        except Exception:
            self.receipt('failure', {'phase': self.phase, 'completedFields': self.completed,
                'uncertainField': self.pending, 'mayHaveApplied': self.pending is not None,
                'automaticRetryAllowed': False, 'attendedReconciliationRequired': True})
            raise d.Refused('provider_configuration_refused') from None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check-admission', action='store_true')
    parser.add_argument('--receipts', default='provider-config-receipts')
    args = parser.parse_args()
    try:
        source = trusted_dispatch(os.environ)
        approved = admission(d.strict_json(ADMISSION.read_text()), d.utcnow())
        d.current_main(source)
        if args.check_admission:
            print('provider_configuration_admitted')
            return 0
        raw = os.environ.pop('DEMETER_BROKER_PROVIDER_CONFIG', '')
        desired = credentials(raw)
        del raw
        token = os.environ.pop('RENDER_API_KEY', '')
        require(bool(token), 'render_token_missing')
        def api(method, path, body=None):
            # Mutation allowlist lives at the final network boundary as well.
            require(method == 'GET' or method == 'PUT' and path in {BASE + '/env-vars/' + k for k in KEYS}
                    and isinstance(body, dict) and set(body) == {'value'}, 'transport_operation')
            return d.request(method, 'https://api.render.com/v1' + path, token, body, exact_status=True)
        Configure(approved, desired, args.receipts, source, api).run(lambda: d.current_main(source))
        print('provider_configuration_readback_verified')
        return 0
    except Exception:
        # Provider responses, input values and exception strings never reach logs.
        print('provider_configuration_refused', file=sys.stderr)
        return 1


if __name__ == '__main__':
    raise SystemExit(main())

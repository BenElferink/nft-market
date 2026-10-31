#!/usr/bin/env python3
"""Render a secret-free Blueprint for one reviewed private Docker Hub digest.

Writes JSON, which is valid YAML. Does not provision resources or activate trading.
The existing PostgreSQL database stays outside Blueprint lifecycle management.
"""
import argparse
import json
import re
from pathlib import Path


def blueprint(image, credential, database_host):
    if not re.fullmatch(r'docker\.io/[a-z0-9][a-z0-9_-]*/aggro-backend@sha256:[a-f0-9]{64}', image):
        raise ValueError('an immutable Docker Hub aggro-backend digest is required')
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9 _.-]{0,79}', credential):
        raise ValueError('exact existing Render registry credential name required')
    if not re.fullmatch(r'dpg-[a-z0-9]+(?:-[a-z0-9]+)*', database_host):
        raise ValueError('exact private Render database host required')

    def fixed(key, value):
        return {'key': key, 'value': str(value)}

    def secret(key):
        return {'key': key, 'sync': False}

    def service(role, name, kind, plan, pool):
        env = [fixed('RUNTIME_PLATFORM', 'render'), fixed('DATABASE_CONNECTION_MODE', 'render-private-tls'),
               fixed('DATABASE_SSL_SERVERNAME', database_host), secret('DATABASE_URL'),
               fixed('DATABASE_MAX_CONNECTIONS', pool), fixed('NETWORK', 'mainnet'),
               fixed('MARKET_IS_LIVE', 'false')]
        result = {'name': name, 'type': kind, 'runtime': 'image', 'region': 'ohio', 'plan': plan,
                  'image': {'url': image, 'creds': {'fromRegistryCreds': {'name': credential}}},
                  'dockerCommand': '/app/entrypoint ' + role, 'envVars': env}
        if kind != 'cron':
            result.update(numInstances=1, maxShutdownDelaySeconds=45)
            env.extend([fixed('PORT', 10000), fixed('GOMEMLIMIT', '1536MiB' if role == 'broker' else '384MiB')])
        if kind == 'web':
            result['healthCheckPath'] = '/health/ready'
        if role in ('api', 'broker', 'fee-authorizer'):
            env.extend([fixed('SERVICE_CA_FILE', '/etc/secrets/ca.pem'),
                        fixed('SERVICE_CERT_FILE', '/etc/secrets/service.pem'),
                        fixed('SERVICE_KEY_FILE', '/etc/secrets/service.key')])
        if role in ('api', 'fee-authorizer'):
            env.extend([secret('BROKER_ORIGIN'), secret('FEE_AUTHORIZER_URL')])
        if role in ('api', 'broker', 'fee-authorizer', 'backup'):
            env.extend([fixed('AWS_REGION', 'us-east-2'), secret('AWS_ROLE_ARN')])
        if role == 'api':
            env.extend([fixed('STOREFRONT_ORIGIN', 'https://aggro.pro'), secret('API_ORIGIN'), secret('MEDIA_BUCKET')])
        elif role == 'broker':
            env.extend([fixed('BROKER_MODE', 'standby'), fixed('HISTORY_SOURCE', 'adder'), secret('UTXORPC_URL'), secret('UTXORPC_API_KEY'),
                        fixed('UTXORPC_ORIGINAL_CBOR_VERIFIED', 'false'),
                        fixed('UTXORPC_METERING_VERIFIED', 'false'),
                        secret('OGMIOS_URL'), secret('OGMIOS_API_KEY'),
                        secret('KUPO_URL'), secret('KUPO_API_KEY'),
                        fixed('EVIDENCE_ARCHIVE_ENABLED', 'true'), fixed('EVIDENCE_ARCHIVE_EVICTION_ENABLED', 'false'),
                        secret('EVIDENCE_ARCHIVE_BUCKET'), fixed('EVIDENCE_ARCHIVE_PREFIX', 'evidence/')])
        elif role == 'admin':
            env.extend([secret('CONSOLE_ORIGIN'), secret('CONSOLE_PASSWORD_HASH')])
        elif role == 'backup':
            result['schedule'] = '0 3 * * *'
            env.extend([secret('BACKUP_BUCKET'), fixed('BACKUP_PREFIX', 'database/'),
                        secret('MEDIA_BUCKET'), secret('EVIDENCE_ARCHIVE_BUCKET'), fixed('EVIDENCE_ARCHIVE_PREFIX', 'evidence/')])
        return result

    return {'previews': {'generation': 'off'}, 'services': [
        service('api', 'aggro-render-api', 'web', 'starter', 2),
        service('broker', 'aggro-render-broker', 'pserv', 'standard', 4),
        service('fee-authorizer', 'aggro-render-authorizer', 'pserv', 'starter', 2),
        service('admin', 'aggro-render-console', 'web', 'starter', 2),
        service('backup', 'aggro-render-backup', 'cron', 'starter', 1),
    ]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image', required=True)
    parser.add_argument('--registry-credential', required=True)
    parser.add_argument('--database-host', required=True)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    value = blueprint(args.image, args.registry_credential, args.database_host)
    with args.output.open('x', encoding='utf-8') as output:
        json.dump(value, output, indent=2)
        output.write('\n')


if __name__ == '__main__':
    main()

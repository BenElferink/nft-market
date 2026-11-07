#!/usr/bin/env python3
"""GitHub-only, image and display-name delivery of the existing inactive Render foundation.

No credentials or response bodies are written to receipts. An uncertain mutation
stops delivery; this program never retries a PATCH/POST or initiates rollback.
"""
import argparse
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import sys
import time
import urllib.error
import urllib.request

REPOSITORY = 'BenElferink/nft-market'
IMAGE = 'docker.io/belferink1996/nft-market'
# Bounded migration admission only; publication always targets IMAGE.
PREVIOUS_IMAGE = 'docker.io/belferink1996/aggro-backend'
WORKSPACE = 'tea-dbiu4c2jnfac73bkd3n0'
ENVIRONMENT = 'evm-dbiv2bajnfac73bmtu50'
REGISTRY = 'rgc-dbnf2vajnfac73c75hk0'
DATABASE = 'dpg-dbiv2bcs728c738d67f0-a'
# Order is intentional: keep the broker available before replacing its clients.
ROLES = {
    'broker': ('srv-dbj2g18473hc73b07vr0', 'private_service', 'standard', 'broker'),
    'api': ('srv-dbj31gajnfac73c0vke0', 'web_service', 'starter', 'api'),
    'console': ('srv-dbj304mc6qcc73bb097g', 'web_service', 'starter', 'admin'),
    'authorizer': ('srv-dbj305m7bikc73e9c8cg', 'private_service', 'starter', 'fee-authorizer'),
    'backup': ('crn-dbj3e4fb9u1s73cupvqg', 'cron_job', 'starter', 'backup'),
}
TERMINAL_FAILURES = {'build_failed', 'update_failed', 'pre_deploy_failed', 'canceled', 'deactivated'}
REQUIRED_CI = {
    'Go backend': '.github/workflows/backend.yml',
    'Docker images': '.github/workflows/docker.yml',
    'Deploy tooling': '.github/workflows/deploy-tools.yml',
    'Dependency audit': '.github/workflows/dependency-audit.yml',
}
ACTIVE_DEPLOYS = {'created', 'build_in_progress', 'pre_deploy_in_progress', 'update_in_progress'}


class Refused(Exception):
    pass


def require(condition, code):
    if not condition:
        raise Refused(code)


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(',', ':')).encode()).hexdigest()


def strict_json(data):
    def pairs(items):
        result = {}
        for key, value in items:
            require(key not in result, 'duplicate_json_key')
            result[key] = value
        return result
    return json.loads(data, object_pairs_hook=pairs)


def utcnow():
    return dt.datetime.now(dt.timezone.utc)


def timestamp(value):
    parsed = dt.datetime.fromisoformat(value.replace('Z', '+00:00'))
    require(parsed.tzinfo is not None, 'timestamp_timezone')
    return parsed


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise Refused('http_redirect')


def request(method, url, token=None, body=None, expected=200, allow_missing=False, exact_status=False):
    headers = {'Accept': 'application/json', 'User-Agent': 'aggro-github-delivery'}
    if token:
        headers['Authorization'] = 'Bearer ' + token
    if body is not None:
        headers['Content-Type'] = 'application/json'
    req = urllib.request.Request(url, data=None if body is None else json.dumps(body).encode(), headers=headers, method=method)
    try:
        with urllib.request.build_opener(NoRedirect()).open(req, timeout=20) as response:
            require(response.status == expected or (not exact_status and method == 'POST' and response.status in (201, 202)), 'http_status')
            raw = response.read(2 * 1024 * 1024 + 1)
            require(len(raw) <= 2 * 1024 * 1024, 'http_response_limit')
            return strict_json(raw)
    except urllib.error.HTTPError as exc:
        try:
            if allow_missing and method == 'GET' and exc.code == 404:
                return None
            if exc.code == expected:
                raw = exc.read(65537)
                require(len(raw) <= 65536, 'http_response_limit')
                return strict_json(raw)
            raise Refused('http_request_failed') from None
        finally:
            exc.close()
    except (urllib.error.URLError, TimeoutError, OSError, ValueError):
        raise Refused('http_request_failed') from None


def write_receipt(path, value):
    with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'w') as stream:
        json.dump(value, stream, indent=2)
        stream.flush()
        os.fsync(stream.fileno())


def private_repository(source, directory='repository-receipts'):
    """Create only the absent fixed private repository; no retry or upgrade."""
    require(re.fullmatch(r'[a-f0-9]{40}', source), 'source_sha')
    secret = os.environ.get('DOCKER_HUB_TOKEN')
    require(isinstance(secret, str) and bool(secret), 'hub_credential_required')
    auth = request('POST', 'https://hub.docker.com/v2/auth/token', body={
        'identifier': 'belferink1996', 'secret': secret})
    token = auth.get('access_token')
    require(isinstance(token, str) and 0 < len(token) <= 16384, 'hub_authentication')
    base = 'https://hub.docker.com/v2/namespaces/belferink1996/repositories'
    repo = request('GET', base + '/nft-market', token, allow_missing=True)
    root = None
    if repo is None:
        root = Path(directory)
        root.mkdir(mode=0o700, parents=True, exist_ok=False)
        body = {'name': 'nft-market', 'namespace': 'belferink1996', 'registry': 'docker.io', 'is_private': True}
        write_receipt(root / 'create-intent.json', {'source': source, 'at': utcnow().isoformat(), 'target': IMAGE, 'private': True, 'automaticRetry': False})
        request('POST', base, token, body, expected=201, exact_status=True)
        # Only an independent authenticated read admits publication, never POST's response.
        repo = request('GET', base + '/nft-market', token)

    require(repo.get('namespace') == 'belferink1996' and repo.get('name') == 'nft-market'
            and repo.get('repository_type') == 'image' and repo.get('is_private') is True,
            'private_repository_required')
    permissions = repo.get('permissions', {})
    require(permissions.get('read') is True and permissions.get('write') is True, 'hub_repository_permissions')
    created = root is not None
    if root is None:
        root = Path(directory)
        root.mkdir(mode=0o700, parents=True, exist_ok=False)
    write_receipt(root / 'verified-private.json', {'source': source, 'at': utcnow().isoformat(),
                  'target': IMAGE, 'privateVerified': True, 'created': created})


def github(path):
    return request('GET', 'https://api.github.com/repos/' + REPOSITORY + path, os.environ['GH_TOKEN'])


def context(source):
    require(re.fullmatch(r'[a-f0-9]{40}', source), 'source_sha')
    require(os.environ.get('GITHUB_ACTIONS') == 'true' and os.environ.get('GITHUB_REPOSITORY') == REPOSITORY, 'github_only')
    require(os.environ.get('GITHUB_EVENT_NAME') == 'workflow_run', 'merged_workflow_only')
    event = strict_json(Path(os.environ['GITHUB_EVENT_PATH']).read_bytes())['workflow_run']
    require(event['head_repository']['full_name'] == REPOSITORY and event['head_branch'] == 'main'
            and event['head_sha'] == source and event['event'] == 'push'
            and event['name'] == 'Docker images' and event['path'] == '.github/workflows/docker.yml'
            and event['conclusion'] == 'success', 'upstream_workflow')


def current_main(source):
    require(github('/git/ref/heads/main')['object']['sha'] == source, 'superseded_revision')


def ci_gate(source, sleep=time.sleep, monotonic=time.monotonic, budget=2700):
    context(source)
    pulls = github('/commits/' + source + '/pulls?per_page=100')
    require(isinstance(pulls, list) and len(pulls) < 100 and any(
        p.get('merged_at') and p['merge_commit_sha'] == source and p['base']['ref'] == 'main'
        and p['base']['repo']['full_name'] == REPOSITORY for p in pulls), 'merged_pull_required')
    deadline = monotonic() + budget
    previous = None
    stable = 0
    while monotonic() < deadline:
        current_main(source)
        response = github('/actions/runs?event=push&head_sha=' + source + '&per_page=100')
        runs = response['workflow_runs']
        require(0 < response['total_count'] < 100 and len(runs) == response['total_count'], 'ci_run_limit')
        # The newest attempt of each workflow is authoritative; never use an older success.
        latest = {}
        for run in sorted(runs, key=lambda r: (r['run_number'], r['run_attempt']), reverse=True):
            require(run['head_sha'] == source and run['head_branch'] == 'main' and run['event'] == 'push', 'ci_identity')
            latest.setdefault(run['workflow_id'], run)
        required_present = all(any(r['name'] == name and r['path'] == path for r in latest.values())
                               for name, path in REQUIRED_CI.items())
        require(all(r['status'] != 'completed' or r['conclusion'] == 'success' for r in latest.values()), 'ci_failed')
        state = [(r['id'], r['run_attempt'], r['status'], r['conclusion']) for r in latest.values()]
        if required_present and all(r['status'] == 'completed' for r in latest.values()) and state == previous:
            stable += 1
            if stable == 2:
                return
        else:
            stable = 0
        previous = state
        sleep(30)
    raise Refused('ci_timeout')


def manifest(path, image_digest):
    require(re.fullmatch(r'sha256:[a-f0-9]{64}', image_digest), 'image_digest')
    raw = Path(path).read_bytes()
    require('sha256:' + hashlib.sha256(raw).hexdigest() == image_digest, 'registry_digest_mismatch')
    data = strict_json(raw)
    entries = data['manifests']
    platforms = [m for m in entries if m['platform'].get('os') != 'unknown']
    require(len(platforms) == 1 and platforms[0]['platform'] == {'architecture': 'amd64', 'os': 'linux'}, 'image_platform')
    result = platforms[0]['digest']
    require(re.fullmatch(r'sha256:[a-f0-9]{64}', result), 'platform_digest')
    return result


class Delivery:
    def __init__(self, source, image_digest, platform, directory, api=None, sleep=time.sleep, clock=utcnow):
        self.source = source
        self.image = IMAGE + '@' + image_digest
        self.platform = platform
        self.root = Path(directory)
        self.root.mkdir(mode=0o700, parents=True, exist_ok=False)
        self.api = api or (lambda method, path, body=None: request(method, 'https://api.render.com/v1' + path, os.environ['RENDER_API_KEY'], body))
        self.sleep, self.clock = sleep, clock
        self.started = clock()
        self.before = {}
        self.database_before = None
        self.completed = {}

    def receipt(self, name, value):
        record = {'source': self.source, 'image': self.image, 'platform': self.platform, 'at': self.clock().isoformat(), **value}
        write_receipt(self.root / (name + '.json'), record)

    def path(self, role, suffix=''):
        return '/services/' + ROLES[role][0] + suffix

    def collection(self, role, suffix, wrapper, key, value):
        rows = self.api('GET', self.path(role, suffix + '?limit=100'))
        require(isinstance(rows, list) and len(rows) < 100, 'collection_limit')
        result = {}
        for row in rows:
            item = row[wrapper]
            require(item[key] not in result, 'collection_duplicate')
            result[item[key]] = item[value]
        return result

    def quiet(self, role):
        if role != 'backup':
            rows = self.api('GET', self.path(role, '/jobs?limit=100'))
            require(isinstance(rows, list) and len(rows) < 100, 'job_limit')
            require(all(r.get('job', r)['serviceId'] == ROLES[role][0] and r.get('job', r)['status'] in ('succeeded', 'failed', 'canceled') for r in rows), 'active_job')
            return
        rows = self.api('GET', self.path(role, '/events?limit=100'))
        require(isinstance(rows, list) and len(rows) < 100, 'event_limit')
        starts, ends = set(), set()
        for row in rows:
            event = row['event']
            require(event['serviceId'] == ROLES[role][0], 'event_identity')
            if event['type'] in ('cron_job_run_started', 'cron_job_run_ended'):
                run = event['details']['cronJobRunId']
                require(re.fullmatch(re.escape(ROLES[role][0]) + r'-[0-9]+', run), 'cron_run_identity')
                (starts if event['type'] == 'cron_job_run_started' else ends).add(run)
        require(starts <= ends, 'cron_running')

    def window(self, initial=False):
        now = self.clock()
        require((now - self.started).total_seconds() < 5400, 'rollout_timeout')
        # Reserve the entire 90-minute rollout before the daily backup exclusion.
        lower = dt.time(0, 55) if initial else dt.time(2, 29, 30)
        require(not lower <= now.time().replace(tzinfo=None) <= dt.time(3, 30), 'backup_window')

    def state(self, role, image=None, name=None):
        sid, kind, plan, command = ROLES[role]
        service = self.api('GET', self.path(role))
        details = service['serviceDetails']
        require(service['id'] == sid and service['name'] in ('aggro-render-' + role, 'nft-market-' + role)
                and service['ownerId'] == WORKSPACE and service['environmentId'] == ENVIRONMENT
                and service['type'] == kind and service['registryCredential']['id'] == REGISTRY
                and service['autoDeployTrigger'] == 'off', 'service_identity')
        require(any(re.fullmatch(re.escape(repo) + r'@sha256:[a-f0-9]{64}', service['imagePath'])
                    for repo in (PREVIOUS_IMAGE, IMAGE)), 'current_image')
        require(isinstance(service['slug'], str) and bool(service['slug']), 'service_slug')
        if name:
            require(service['name'] == name, 'service_name_drift')
        if image:
            require(service['imagePath'] == image, 'image_drift')
        require(details['runtime'] == 'image' and details['region'] == 'ohio' and details['plan'] == plan
                and details['envSpecificDetails']['dockerCommand'] == '/app/entrypoint ' + command
                and not details.get('disk') and not details.get('autoscaling', {}).get('enabled', False), 'service_configuration')
        require(details['schedule'] == '0 3 * * *' if role == 'backup' else details['numInstances'] == 1, 'service_capacity')
        expected_predeploy = ''
        if role in ('api', 'broker'):
            expected_predeploy = ('/app/runtimecheck --mode identity --account 374315430813 --role-arn '
                                  'arn:aws:iam::374315430813:role/aggro-render-' + role + ' --service-id ' + sid
                                  + ' --workspace-id ' + WORKSPACE + ' --environment-id ' + ENVIRONMENT)
        require((details['envSpecificDetails'].get('preDeployCommand') or '') == expected_predeploy
                and (not details.get('preDeployCommand') or details['preDeployCommand'] == expected_predeploy), 'predeploy_command')
        env = self.collection(role, '/env-vars', 'envVar', 'key', 'value')
        secrets = self.collection(role, '/secret-files', 'secretFile', 'name', 'content')
        require(env.get('DATABASE_SSL_SERVERNAME') == DATABASE, 'database_private_host')
        require(env['MARKET_IS_LIVE'] == 'false' and env['RUNTIME_PLATFORM'] == 'render', 'activation')
        require(not any(env.get(k) for k in ('AWS_ACCESS_KEY_ID', 'AWS_SECRET_ACCESS_KEY', 'AWS_SESSION_TOKEN', 'CONTRACT_RELEASE_FILE', 'AWS_KMS_KEY_ARN')), 'runtime_credentials_or_release')
        if role == 'broker':
            require(env['BROKER_MODE'] == 'standby' and env['UTXORPC_ORIGINAL_CBOR_VERIFIED'] == 'false' and env['UTXORPC_METERING_VERIFIED'] == 'false', 'broker_activation')
        groups = self.api('GET', '/env-groups?ownerId=' + WORKSPACE + '&limit=100')
        require(isinstance(groups, list) and len(groups) < 100, 'group_limit')
        for row in groups:
            links = row.get('envGroup', row)['serviceLinks']
            require(isinstance(links, list) and not any(link['id'] == sid for link in links), 'linked_environment_group')
        self.quiet(role)
        return {'name': service['name'], 'image': service['imagePath'], 'config': digest({'slug': service['slug'], 'details': details, 'env': env, 'secrets': secrets, 'createdAt': service['createdAt']})}

    def latest(self, role, image, deploy_id=None, platform=None):
        rows = self.api('GET', self.path(role, '/deploys?limit=1'))
        require(isinstance(rows, list) and len(rows) == 1, 'latest_deploy')
        identifier = rows[0]['deploy']['id']
        require(re.fullmatch(r'dep-[a-z0-9]{20}', identifier), 'deploy_id')
        if deploy_id:
            require(identifier == deploy_id, 'newer_deploy')
        detail = self.api('GET', self.path(role, '/deploys/' + identifier))
        require(detail['id'] == identifier, 'deploy_identity')
        reference = detail['image'].get('ref')
        if role == 'backup' and reference == '':
            # Render cron deploys omit ref. Bind the configured digest via the
            # service and still verify the resolved platform below on every poll.
            service = self.api('GET', self.path(role))
            require(service['id'] == ROLES[role][0] and service['imagePath'] == image, 'deploy_identity')
        else:
            require(reference == image, 'deploy_identity')
        sha = detail['image'].get('sha')
        if sha is None or sha == '':
            # Render may not have resolved the image during an early poll.
            # Missing evidence is never accepted as a live deployment.
            require(detail['status'] in ACTIVE_DEPLOYS, 'deploy_platform_missing')
        else:
            require(isinstance(sha, str) and re.fullmatch(r'sha256:[a-f0-9]{64}', sha), 'deploy_platform_shape')
            if platform:
                require(sha == platform, 'deploy_platform')
        return detail

    def unchanged(self, role, image, name):
        state = self.state(role, image, name)
        require(state['config'] == self.before[role]['config'], 'configuration_drift')

    def database_state(self):
        value = self.api('GET', '/postgres/' + DATABASE)
        require(value['id'] == DATABASE and value['owner']['id'] == WORKSPACE
                and value['environmentId'] == ENVIRONMENT and value['region'] == 'ohio'
                and value['version'] == '18' and value['databaseName'] == 'aggro'
                and value['databaseUser'] == 'aggro_owner' and value['plan'] == '1c-4g'
                and value['ipAllowList'] == [] and value['status'] == 'available'
                and value['role'] == 'primary' and value['suspended'] == 'not_suspended'
                and value['name'] in ('aggro-render-pg18', 'nft-market-pg18'), 'database_identity')
        return {'name': value['name'], 'config': digest({k: v for k, v in value.items() if k not in ('name', 'updatedAt')})}

    def rename_database(self):
        before = self.database_state()
        require(before == self.database_before, 'database_drift')
        if before['name'] == 'nft-market-pg18':
            return False
        self.window()
        self.quiet('backup')
        self.window()
        self.receipt('database-name-intent', {'databaseId': DATABASE, 'previousName': before['name'],
                                            'targetName': 'nft-market-pg18', 'config': before['config']})
        self.api('PATCH', '/postgres/' + DATABASE, {'name': 'nft-market-pg18'})
        after = self.database_state()
        require(after['name'] == 'nft-market-pg18' and after['config'] == before['config'], 'database_rename_drift')
        self.receipt('database-name-verified', {'databaseId': DATABASE, 'configurationPreserved': True})
        return True

    def run(self, revision_guard):
        self.window(initial=True)
        self.database_before = self.database_state()
        for role in ROLES:
            state = self.state(role)
            current = self.latest(role, state['image'])
            require(current['status'] == 'live', 'existing_deploy_not_live')
            self.before[role] = {**state, 'deployId': current['id'], 'platform': current['image']['sha']}
        self.receipt('prepared', {'roles': self.before, 'database': self.database_before, 'activation': False})
        # Recheck main once immediately before mutation. New merges queue; never
        # abandon an in-flight rollout halfway merely because main advanced.
        revision_guard()
        if all(self.before[r]['image'] == self.image and self.before[r]['platform'] == self.platform for r in ROLES):
            require(all(self.before[r]['name'] == 'nft-market-' + r for r in ROLES), 'incomplete_name_migration')
            public_health()
            renamed = self.rename_database()
            self.receipt('already-live', {'deployments': {r: self.before[r]['deployId'] for r in ROLES}, 'noMutation': not renamed, 'privateAuthenticatedReadinessVerified': False})
            return
        require(all(self.before[r]['image'] != self.image for r in ROLES), 'partial_previous_rollout')
        for role in ROLES:
            self.window()
            self.unchanged(role, self.before[role]['image'], self.before[role]['name'])
            self.latest(role, self.before[role]['image'], self.before[role]['deployId'], self.before[role]['platform'])
            self.window()
            self.receipt(role + '-patch-intent', {'serviceId': ROLES[role][0], 'previousImage': self.before[role]['image'], 'previousName': self.before[role]['name'], 'targetName': 'nft-market-' + role})
            self.api('PATCH', self.path(role), {'name': 'nft-market-' + role, 'image': {'imagePath': self.image, 'ownerId': WORKSPACE, 'registryCredentialId': REGISTRY}})
            self.unchanged(role, self.image, 'nft-market-' + role)
            self.window()
            self.receipt(role + '-deploy-intent', {'serviceId': ROLES[role][0]})
            issued = self.clock()
            created = self.api('POST', self.path(role, '/deploys'), {})
            identifier = created['id']
            require(re.fullmatch(r'dep-[a-z0-9]{20}', identifier), 'created_deploy_id')
            self.receipt(role + '-created', {'deployId': identifier})
            deadline = self.clock() + dt.timedelta(minutes=17)
            while self.clock() < deadline:
                self.window()
                detail = self.latest(role, self.image, identifier, self.platform)
                require(issued - dt.timedelta(seconds=5) <= timestamp(detail['createdAt']) <= self.clock() + dt.timedelta(seconds=5), 'stale_deploy')
                require(detail['status'] not in TERMINAL_FAILURES, 'deploy_failed')
                if detail['status'] == 'live':
                    break
                require(detail['status'] in ACTIVE_DEPLOYS, 'unknown_deploy_status')
                self.sleep(15)
            else:
                raise Refused('deploy_timeout')
            self.unchanged(role, self.image, 'nft-market-' + role)
            self.completed[role] = identifier
            self.receipt(role + '-live', {'deployId': identifier, 'configurationPreserved': True})
        # Recheck every role after the last deploy, not just at its individual completion.
        for role, identifier in self.completed.items():
            self.unchanged(role, self.image, 'nft-market-' + role)
            require(self.latest(role, self.image, identifier, self.platform)['status'] == 'live', 'final_deploy_status')
        public_health()
        self.rename_database()
        self.receipt('complete', {'deployments': self.completed, 'publicReadinessVerified': True,
                                 'privateAuthenticatedReadinessVerified': False, 'backupRunTriggered': False,
                                 'activationVerified': False, 'tradingEnabled': False})


def public_health():
    for origin in ('https://api.aggro.pro', 'https://console.aggro.pro'):
        require(request('GET', origin + '/health/ready') == {'ok': True}, 'public_readiness')
    config = request('GET', 'https://api.aggro.pro/config')
    require(config['network'] == 'mainnet' and config['tradingAvailable'] is False, 'public_trading_gate')
    request('GET', 'https://console.aggro.pro/api/v1/overview', expected=401)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('mode', choices=('gate', 'repository', 'manifest', 'deploy'))
    parser.add_argument('--source', required=True)
    parser.add_argument('--digest')
    parser.add_argument('--manifest')
    parser.add_argument('--receipts', default='delivery-receipts')
    args = parser.parse_args()
    delivery = None
    try:
        context(args.source)
        if args.mode == 'gate':
            ci_gate(args.source)
        elif args.mode == 'repository':
            current_main(args.source)
            private_repository(args.source)
        elif args.mode == 'manifest':
            print(manifest(args.manifest, args.digest))
        else:
            ci_gate(args.source, budget=90)
            platform = manifest(args.manifest, args.digest)
            delivery = Delivery(args.source, args.digest, platform, args.receipts)
            delivery.run(lambda: current_main(args.source))
    except Exception as exc:
        # Do not emit raw API/URL/JSON/secret-bearing parser exceptions.
        code = str(exc) if isinstance(exc, Refused) else 'unexpected_failure'
        if delivery:
            delivery.receipt('failed', {'code': code, 'completedRoles': list(delivery.completed), 'automaticRetry': False,
                                        'reconciliationRequired': True})
        print('Render delivery refused: ' + code, file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())

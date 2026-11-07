"""One-use owner upgrade for trusted GitHub delivery. No standalone native CLI.

Absent artifact is dormant. Admission is deliberately unarmed until the runtime
PR pins the reviewed SQL, previous release and fresh budget. Remove this module
in the immediate post-upgrade cleanup PR; it is not a migration framework.
"""
import datetime as dt
from decimal import Decimal
import hashlib
import hmac
import json
import os
from pathlib import Path
import re
import signal
import time
from urllib.parse import unquote, urlencode, urlsplit

UPGRADE = 'provider-recovery-budget-v1'
ARTIFACT = 'backend/baseline/upgrades/provider-recovery-budget-v1.sql'
COMMAND = '/app/entrypoint operator upgrade-provider-recovery-v1'
SCHEDULE = '0 0 1 1 *'
WORKSPACE = 'tea-dbiu4c2jnfac73bkd3n0'
ENVIRONMENT = 'evm-dbiv2bajnfac73bmtu50'
DATABASE = 'dpg-dbiv2bcs728c738d67f0-a'
REGISTRY = 'rgc-dbnf2vajnfac73c75hk0'
IMAGE = 'docker.io/belferink1996/nft-market@sha256:'
START = '\x1b[0;34m\x1b[1m==> \x1b[0m\x1b[1mCron job run started\x1b[0m'
END = '\x1b[0;32m\x1b[1m==> \x1b[0m\x1b[1mCron job run finished successfully\x1b[0m'


def stage(delivery, require, timestamp, strict_json, root=Path('.')):
    """Called only after the existing complete inactive preflight/main guard."""
    path = root / ARTIFACT
    if not path.exists():
        delivery.receipt('owner-upgrade-dormant', {'artifactPresent': False, 'ownerAccessed': False})
        return
    admission_path = root / 'scripts/render-owner-upgrade-admission.json'
    require(admission_path.is_file() and not admission_path.is_symlink() and admission_path.stat().st_size <= 16384, 'upgrade_admission_file')
    admission = strict_json(admission_path.read_bytes())
    require(set(admission) == {'upgrade', 'artifactPath', 'artifactSHA256', 'previousImage', 'previousPlatform', 'budget'}, 'upgrade_admission_shape')
    require(admission['upgrade'] == UPGRADE and admission['artifactPath'] == ARTIFACT, 'upgrade_admission_identity')
    require(path.is_file() and not path.is_symlink() and path.stat().st_size <= 256 * 1024, 'upgrade_artifact_file')
    require(re.fullmatch('[a-f0-9]{64}', admission.get('artifactSHA256') or '') and hashlib.sha256(path.read_bytes()).hexdigest() == admission['artifactSHA256'], 'upgrade_artifact_unreviewed')
    require(re.fullmatch(re.escape(IMAGE) + '[a-f0-9]{64}', admission.get('previousImage') or '') and re.fullmatch('sha256:[a-f0-9]{64}', admission.get('previousPlatform') or ''), 'upgrade_previous_release_unarmed')
    require(all(s['image'] == admission['previousImage'] and s['platform'] == admission['previousPlatform'] for s in delivery.before.values()), 'one_use_upgrade_cleanup_required')
    budget = admission['budget']
    require(isinstance(budget, dict) and set(budget) == {'quotedAt', 'priorUSD', 'reservationUSD', 'starterHourlyUSD'}, 'upgrade_budget_unarmed')
    require(0 <= (delivery.clock() - timestamp(budget['quotedAt'])).total_seconds() <= 3600, 'upgrade_budget_stale')
    require(all(isinstance(budget[k], str) and re.fullmatch(r'[0-9]+(?:\.[0-9]+)?', budget[k]) for k in ('priorUSD', 'reservationUSD', 'starterHourlyUSD')), 'upgrade_budget_values')
    prior, reserve, hourly = (Decimal(budget[k]) for k in ('priorUSD', 'reservationUSD', 'starterHourlyUSD'))
    require(all(x.is_finite() and x >= 0 for x in (prior, reserve, hourly)) and hourly > 0 and 1 + hourly / 3 <= reserve <= 2 and prior + reserve <= 50, 'upgrade_budget')
    Controller(delivery, admission, require, timestamp, strict_json).run()


class Controller:
    def __init__(self, delivery, admission, require, timestamp, strict_json):
        self.d, self.a, self.require, self.timestamp, self.json = delivery, admission, require, timestamp, strict_json
        run, attempt = os.environ.get('GITHUB_RUN_ID', ''), os.environ.get('GITHUB_RUN_ATTEMPT', '')
        require(re.fullmatch('[1-9][0-9]{0,19}', run) and re.fullmatch('[1-9][0-9]{0,2}', attempt), 'upgrade_workflow_identity')
        self.name = 'nft-market-owner-upgrade-' + run + '-' + attempt
        self.started = delivery.clock()
        self.deadline = self.started + dt.timedelta(minutes=20)
        self.monotonic_deadline = time.monotonic() + 1200
        self.sid = self.bound = self.run_id = self.deploy_id = None
        self.owner = None
        self.create_intended = self.trigger_intended = False
        self.trigger_at = None
        self.env = {
            'RUNTIME_PLATFORM': 'render', 'NETWORK': 'mainnet', 'MARKET_IS_LIVE': 'false',
            'DATABASE_CONNECTION_MODE': 'render-private-tls', 'DATABASE_MAX_CONNECTIONS': '1',
            'DATABASE_SSL_SERVERNAME': DATABASE, 'RUNTIME_STARTUP_TIMEOUT_SECONDS': '20',
            'DATABASE_OWNER_URL_FILE': '/etc/secrets/database-owner.url',
            'DATABASE_UPGRADE_DEADLINE_UNIX': str(int(self.deadline.timestamp())),
        }

    def receipt(self, name, value):
        self.d.receipt('owner-upgrade-' + name, value)

    def guard(self):
        self.require(self.d.clock() < self.deadline and time.monotonic() < self.monotonic_deadline, 'upgrade_deadline')

    def unchanged(self):
        self.d.unchanged_database()
        for role, state in self.d.before.items():
            self.d.unchanged(role, state['image'], state['name'])
            self.require(self.d.latest(role, state['image'], state['deployId'], state['platform'])['status'] == 'live', 'upgrade_existing_deploy_changed')

    def named(self):
        rows = self.d.api('GET', '/services?' + urlencode({'ownerId': WORKSPACE, 'name': self.name, 'limit': 100}))
        self.require(isinstance(rows, list) and len(rows) < 100, 'upgrade_inventory_bound')
        result = [r['service'] for r in rows if r['service']['name'] == self.name]
        self.require(len(result) <= 1, 'upgrade_name_ambiguous')
        return result

    def bind(self, service):
        sid = service['id']
        self.require(re.fullmatch('crn-[a-z0-9]{20}', sid) and sid != 'crn-dbj3e4fb9u1s73cupvqg', 'upgrade_service_id')
        self.sid = sid  # Retain returned ID before mutable configuration checks.
        created = self.resource_time(service['createdAt'])
        self.require(service['name'] == self.name and service['ownerId'] == WORKSPACE and service['environmentId'] == ENVIRONMENT and self.started - dt.timedelta(seconds=5) <= created <= self.d.clock() + dt.timedelta(seconds=5), 'upgrade_created_identity')
        self.bound = {'id': sid, 'createdAt': created, 'name': self.name}
        self.receipt('created', {'serviceId': sid, 'name': self.name, 'createdAt': created.isoformat()})

    def resource_time(self, value):
        # Native POST nanoseconds are rounded to microseconds in GET readbacks.
        match = re.fullmatch(r'(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})', value)
        self.require(match is not None, 'upgrade_created_timestamp')
        micros = (int((match[2] or '').ljust(9, '0')) + 500) // 1000
        return self.timestamp(match[1] + match[3]) + dt.timedelta(microseconds=micros)

    def resource(self):
        self.require(self.bound is not None, 'upgrade_resource_unbound')
        s = self.d.api('GET', '/services/' + self.sid)
        if s is None:
            return None
        self.require(s['id'] == self.sid and s['name'] == self.name and s['ownerId'] == WORKSPACE and s['environmentId'] == ENVIRONMENT and self.resource_time(s['createdAt']) == self.bound['createdAt'], 'upgrade_resource_replaced')
        return s

    def configuration(self):
        s = self.resource()
        self.require(s is not None, 'upgrade_service_missing')
        details = s['serviceDetails']
        self.require(s['type'] == 'cron_job' and s['autoDeployTrigger'] == 'off' and s['imagePath'] == self.d.image and s['registryCredential']['id'] == REGISTRY, 'upgrade_service_configuration')
        self.require(details['runtime'] == 'image' and details['region'] == 'ohio' and details['plan'] == 'starter' and details['schedule'] == SCHEDULE and details['envSpecificDetails']['dockerCommand'] == COMMAND and not details.get('disk') and not details.get('preDeployCommand') and not details['envSpecificDetails'].get('preDeployCommand'), 'upgrade_service_configuration')
        def collection(suffix, wrapper, key, value):
            rows = self.d.api('GET', '/services/' + self.sid + suffix + '?limit=100')
            self.require(isinstance(rows, list) and len(rows) < 100, 'upgrade_configuration_bound')
            result = {x[wrapper][key]: x[wrapper][value] for x in rows}
            self.require(len(result) == len(rows), 'upgrade_configuration_duplicate')
            return result
        self.require(collection('/env-vars', 'envVar', 'key', 'value') == self.env, 'upgrade_environment')
        files = collection('/secret-files', 'secretFile', 'name', 'content')
        self.require(set(files) == {'database-owner.url'}, 'upgrade_secret_names')
        self.owner_url(files['database-owner.url'])
        self.require(hmac.compare_digest(files['database-owner.url'], self.owner), 'upgrade_secret_drift')
        groups = self.d.api('GET', '/env-groups?ownerId=' + WORKSPACE + '&limit=100')
        self.require(isinstance(groups, list) and len(groups) < 100 and all(not any(link['id'] == self.sid for link in row.get('envGroup', row)['serviceLinks']) for row in groups), 'upgrade_inherited_environment')

    def owner_url(self, value):
        self.require(isinstance(value, str) and 0 < len(value.encode()) <= 8192, 'upgrade_owner_url')
        u = urlsplit(value)
        self.require(u.scheme in ('postgres', 'postgresql') and u.hostname == DATABASE and u.port in (None, 5432) and unquote(u.username or '') == 'aggro_owner' and unquote(u.path) == '/aggro' and bool(u.password) and not u.query and not u.fragment, 'upgrade_owner_identity')
        return value

    def events(self):
        rows = self.d.api('GET', '/services/' + self.sid + '/events?limit=100')
        self.require(isinstance(rows, list) and len(rows) < 100, 'upgrade_events_bound')
        events = [r['event'] for r in rows]
        self.require(all(e['serviceId'] == self.sid for e in events), 'upgrade_event_service')
        return [e for e in events if e['type'] in ('cron_job_run_started', 'cron_job_run_ended')]

    def live(self):
        rows = self.d.api('GET', '/services/' + self.sid + '/deploys?limit=1')
        self.require(isinstance(rows, list) and len(rows) <= 1, 'upgrade_deployment_count')
        if not rows:
            return False
        identifier = rows[0]['deploy']['id']
        self.require(re.fullmatch('dep-[a-z0-9]{20}', identifier), 'upgrade_deployment_id')
        if self.deploy_id is not None:
            self.require(identifier == self.deploy_id, 'upgrade_newer_deployment')
        self.deploy_id = identifier
        dep = self.d.api('GET', '/services/' + self.sid + '/deploys/' + identifier)
        self.require(dep['id'] == identifier and self.timestamp(dep['createdAt']) >= self.started - dt.timedelta(seconds=5), 'upgrade_deployment_identity')
        self.require(dep['status'] not in ('build_failed', 'update_failed', 'pre_deploy_failed', 'canceled', 'deactivated'), 'upgrade_deployment_failed')
        if dep['status'] != 'live':
            self.require(dep['status'] in ('created', 'build_in_progress', 'pre_deploy_in_progress', 'update_in_progress'), 'upgrade_deployment_status')
            return False
        self.require(dep['image'].get('ref') in ('', self.d.image) and dep['image']['sha'] == self.d.platform, 'upgrade_deployment_image')
        return True

    def execute(self):
        self.guard()
        next_tick = dt.datetime(self.started.year + 1, 1, 1, tzinfo=dt.timezone.utc)
        self.require(self.deadline + dt.timedelta(minutes=10) < next_tick, 'upgrade_scheduled_window')
        self.require(not self.named(), 'upgrade_name_exists')
        inventory = self.d.api('GET', '/services?' + urlencode({'ownerId': WORKSPACE, 'limit': 100}))
        self.require(isinstance(inventory, list) and len(inventory) < 100 and all(not row['service']['name'].startswith('nft-market-owner-upgrade-') for row in inventory), 'upgrade_previous_resource_requires_cleanup')
        self.unchanged()
        info = self.d.api('GET', '/postgres/' + DATABASE + '/connection-info')
        owner = self.owner_url(info['internalConnectionString'])
        self.owner = owner
        del info
        body = {'type': 'cron_job', 'name': self.name, 'ownerId': WORKSPACE, 'environmentId': ENVIRONMENT,
                'autoDeployTrigger': 'off', 'image': {'ownerId': WORKSPACE, 'imagePath': self.d.image, 'registryCredentialId': REGISTRY},
                'envVars': [{'key': k, 'value': v} for k, v in self.env.items()], 'secretFiles': [{'name': 'database-owner.url', 'content': owner}],
                'serviceDetails': {'runtime': 'image', 'region': 'ohio', 'plan': 'starter', 'schedule': SCHEDULE, 'envSpecificDetails': {'dockerCommand': COMMAND}}}
        self.receipt('create-intent', {'name': self.name, 'databaseId': DATABASE, 'deadline': self.deadline.isoformat(), 'upgrade': UPGRADE, 'artifactSHA256': self.a['artifactSHA256']})
        self.create_intended = True
        self.guard()
        try:
            result = self.d.api('POST', '/services', body)
        finally:
            del body, owner
        self.bind(result['service'])
        if result.get('deployId'):
            self.require(re.fullmatch('dep-[a-z0-9]{20}', result['deployId']), 'upgrade_deployment_id')
            self.deploy_id = result['deployId']
        self.configuration()
        ready_by = min(self.deadline, self.started + dt.timedelta(minutes=10))
        while not self.live():
            self.require(self.d.clock() < ready_by, 'upgrade_deployment_timeout')
            self.guard()
            self.d.sleep(15)
        self.configuration()
        self.require(not self.events(), 'upgrade_prior_run')
        self.unchanged()
        self.guard()
        self.receipt('trigger-intent', {'serviceId': self.sid, 'deployId': self.deploy_id})
        self.trigger_intended = True
        self.trigger_at = self.d.clock()
        try:
            result = self.d.api('POST', '/cron-jobs/' + self.sid + '/runs', {})
        except Exception:
            result = {'id': self.reconcile_trigger()}
        self.require(re.fullmatch(re.escape(self.sid) + '-[0-9]+', result['id']), 'upgrade_run_id')
        self.run_id = result['id']
        self.receipt('triggered', {'serviceId': self.sid, 'runId': self.run_id})
        while True:
            self.guard()
            events = self.events()
            self.require(all(e['details']['cronJobRunId'] == self.run_id for e in events), 'upgrade_extra_run')
            starts = [e for e in events if e['type'] == 'cron_job_run_started']
            ends = [e for e in events if e['type'] == 'cron_job_run_ended']
            self.require(len(starts) <= 1 and len(ends) <= 1, 'upgrade_duplicate_event')
            if ends:
                self.require(len(starts) == 1, 'upgrade_missing_start')
                begin, end = self.timestamp(starts[0]['timestamp']), self.timestamp(ends[0]['timestamp'])
                self.require(self.trigger_at - dt.timedelta(seconds=1) <= begin <= end <= min(self.deadline, self.d.clock() + dt.timedelta(seconds=5)) and end - begin <= dt.timedelta(seconds=90), 'upgrade_run_window')
                status = ends[0]['details'].get('status')
                self.receipt('terminal', {'serviceId': self.sid, 'runId': self.run_id, 'status': status if status in ('successful', 'unsuccessful', 'canceled') else 'unknown', 'startedAt': begin.isoformat(), 'endedAt': end.isoformat()})
                self.read_logs(begin, end, status)
                break
            self.d.sleep(15)
        self.configuration()
        self.require(self.live(), 'upgrade_final_deployment')
        self.unchanged()
        self.receipt('sql-accepted', {'upgrade': UPGRADE, 'artifactSHA256': self.a['artifactSHA256'], 'serviceId': self.sid, 'runId': self.run_id, 'databaseId': DATABASE, 'tradingEnabled': False})

    def reconcile_trigger(self):
        for attempt in range(3):
            self.guard()
            events = self.events()
            runs = {e['details']['cronJobRunId'] for e in events}
            self.require(len(runs) <= 1 and all(self.timestamp(e['timestamp']) >= self.trigger_at - dt.timedelta(seconds=1) for e in events), 'upgrade_trigger_ambiguous')
            if runs:
                value = runs.pop()
                self.receipt('trigger-reconciled', {'serviceId': self.sid, 'runId': value})
                return value
            if attempt < 2:
                self.d.sleep(15)
        self.require(False, 'upgrade_trigger_unresolved')

    def read_logs(self, begin, end, status):
        query = urlencode({'ownerId': WORKSPACE, 'resource': self.sid, 'type': 'app', 'startTime': begin.isoformat(), 'endTime': end.isoformat(), 'direction': 'forward', 'limit': 100})
        for attempt in range(3):
            self.guard()
            raw = self.d.api('GET', '/logs?' + query)
            self.require(isinstance(raw, dict) and raw.get('hasMore') is False and isinstance(raw.get('logs'), list) and len(raw['logs']) < 100, 'upgrade_log_bounds')
            safe, unknown = [], 0
            previous = begin
            for row in raw['logs']:
                pairs = row.get('labels', [])
                labels = {x['name']: x['value'] for x in pairs}
                self.require(len(labels) == len(pairs) and labels.get('resource') == self.sid and labels.get('type') == 'app' and begin <= self.timestamp(row['timestamp']) <= end, 'upgrade_log_attribution')
                stamp = self.timestamp(row['timestamp'])
                self.require(stamp >= previous, 'upgrade_log_order')
                previous = stamp
                message = row.get('message')
                if message in (START, END) and set(labels) == {'resource', 'type'}:
                    safe.append({'kind': 'start' if message == START else 'end'})
                    continue
                value = None
                try:
                    value = self.json(message)
                except (ValueError, TypeError):
                    pass
                if isinstance(value, dict) and set(value) == {'upgrade', 'artifactSHA256', 'applied', 'baseIdentity', 'tradingEnabled'} and value['upgrade'] == UPGRADE and value['artifactSHA256'] == self.a['artifactSHA256'] and type(value['applied']) is bool and value['baseIdentity'] == 'aggro-render-v1' and value['tradingEnabled'] is False and re.fullmatch(re.escape(self.sid) + '-[a-z0-9]+', labels.get('instance', '')):
                    safe.append({'kind': 'receipt', 'value': value})
                else:
                    unknown += 1
            self.receipt('log-observation-' + str(attempt), {'safeRecords': safe, 'unknownCount': unknown, 'rowCount': len(raw['logs'])})
            self.require(unknown == 0 and status == 'successful', 'upgrade_run_or_log_failure')
            if [r['kind'] for r in safe] == ['start', 'receipt', 'end']:
                return
            self.require(len([r for r in safe if r['kind'] == 'receipt']) <= 1, 'upgrade_duplicate_receipt')
            if attempt < 2:
                self.d.sleep(15)
        self.require(False, 'upgrade_receipt_incomplete')

    def cleanup(self):
        if not self.create_intended:
            return True
        if self.bound is None:
            rows = self.named()
            # A missing response followed by absence cannot prove create never happened.
            self.require(len(rows) == 1, 'upgrade_create_unresolved')
            self.bind(rows[0])
        service = self.resource()
        if service is not None:
            self.receipt('delete-intent', {'serviceId': self.sid})
            if self.trigger_intended:
                try:
                    self.d.api('DELETE', '/cron-jobs/' + self.sid + '/runs')
                except Exception:
                    pass  # Exact service deletion is still attempted.
            try:
                self.d.api('DELETE', '/services/' + self.sid)
            except Exception:
                pass  # Lost response is reconciled by GET, never blind retry.
            self.require(self.resource() is None, 'upgrade_delete_unresolved')
        self.require(not self.named(), 'upgrade_name_remains')
        return True

    def run(self):
        def interrupted(signum, frame):
            self.require(False, 'upgrade_interrupted')
        signals = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)
        previous = {s: signal.signal(s, interrupted) for s in signals}
        complete = False
        try:
            self.execute()
        finally:
            self.owner = None
            # Repeated shutdown signals cannot interrupt the one bounded cleanup attempt.
            for s in signals:
                signal.signal(s, signal.SIG_IGN)
            try:
                complete = self.cleanup()
            finally:
                self.receipt('cleanup', {'complete': complete, 'serviceId': self.sid, 'productionDatabaseDeleted': False})
                for s, handler in previous.items():
                    signal.signal(s, handler)
        self.require(complete, 'upgrade_cleanup_unresolved')

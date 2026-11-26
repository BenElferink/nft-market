#!/usr/bin/env python3
"""One GitHub-only qualification on the existing backup cron; dormant by default."""
import argparse
import copy
import datetime as dt
import importlib.util
import json
import os
from pathlib import Path
import re
import signal
import sys
import time
from urllib.parse import urlencode
import uuid

_spec = importlib.util.spec_from_file_location('backup_delivery', Path(__file__).with_name('render-delivery.py'))
d = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(d)
require = d.require
SID = d.ROLES['backup'][0]
BASE = '/services/' + SID
RUNS = '/cron-jobs/' + SID + '/runs'
ORIGINAL = '/app/entrypoint backup'
QUALIFICATION_ID = '15b8b58f-1fa2-4c42-8358-240c7ae55af8'
COMMAND = '/usr/bin/timeout --preserve-status -k 15s 600s /app/entrypoint backup --qualification ' + QUALIFICATION_ID
ADMISSION = Path(__file__).with_name('render-backup-qualification-admission.json')
DIRECTORY = Path('backup-qualification-receipts')
TERMINAL = {'successful', 'unsuccessful', 'canceled'}
# Mirrors backend/internal/backup: the v2 reader's reference and segment
# ceilings, the manifest byte bound and the dump chunk ceiling.
MAX_REFERENCES = 10_000_000
MAX_SEGMENTS = 1024
MAX_MANIFEST_BYTES = 48 * 1024 * 1024
MAX_CHUNKS = 161
MAX_DUMP_BYTES = 20 * 1024 * 1024 * 1024
# A newly completed run also reports its sizes (#249) and, since the v2 writer
# (#305), the references it pinned first and its reference segments, and since
# bounded verification (#306), its verification pass.
RECEIPT_KEYS = {'id', 'manifest', 'alreadyComplete', 'qualification', 'sourceReferences', 'dumpBytes', 'chunks',
                'newReferences', 'referenceSegments', 'verifySeconds', 'verifiedReferences', 'sweepCycleDays'}


def trusted(env):
    require(env.get('GITHUB_ACTIONS') == 'true' and env.get('GITHUB_REPOSITORY') == d.REPOSITORY
            and env.get('GITHUB_EVENT_NAME') == 'workflow_dispatch' and env.get('GITHUB_REF') == 'refs/heads/main'
            and env.get('GITHUB_RUN_ATTEMPT') == '1'
            and env.get('GITHUB_WORKFLOW_REF') == d.REPOSITORY + '/.github/workflows/render-backup-qualification.yml@refs/heads/main', 'github_context')
    source = env.get('GITHUB_SHA', '')
    require(re.fullmatch('[a-f0-9]{40}', source) and re.fullmatch('[0-9]+', env.get('GITHUB_RUN_ID', '')), 'github_identity')
    return source


def approved(value, now):
    require(set(value) == {'schemaVersion', 'executionApproved', 'qualificationId', 'expiresAt', 'notBeforeSnapshot',
                          'roles', 'backupBucket', 'backupPrefix', 'minimumSourceReferences', 'budget'}, 'admission_shape')
    require(type(value['schemaVersion']) is int and value['schemaVersion'] == 1
            and value['executionApproved'] is True and value['qualificationId'] == QUALIFICATION_ID, 'admission_dormant')
    require(dt.timedelta(minutes=20) <= d.timestamp(value['expiresAt']) - now <= dt.timedelta(hours=24), 'admission_expiry')
    require(now - dt.timedelta(hours=4) <= d.timestamp(value['notBeforeSnapshot']) <= now, 'snapshot_window')
    require(set(value['roles']) == set(d.ROLES), 'role_pins')
    images = set()
    for role, pin in value['roles'].items():
        require(set(pin) == {'image', 'platform', 'deployId', 'config'}, 'role_pin_fields')
        require(isinstance(pin['image'], str) and re.fullmatch(re.escape(d.IMAGE) + '@sha256:[a-f0-9]{64}', pin['image'])
                and isinstance(pin['platform'], str) and re.fullmatch('sha256:[a-f0-9]{64}', pin['platform'])
                and isinstance(pin['deployId'], str) and re.fullmatch('dep-[a-z0-9]{20}', pin['deployId'])
                and isinstance(pin['config'], str) and re.fullmatch('[a-f0-9]{64}', pin['config']), 'role_pin_value')
        images.add((pin['image'], pin['platform']))
    require(len(images) == 1, 'shared_image')
    require(value['backupBucket'] == 'aggro-backup-374315430813-us-east-2' and value['backupPrefix'] == 'database/'
            and type(value['minimumSourceReferences']) is int and 1 <= value['minimumSourceReferences'] <= MAX_REFERENCES, 'output_scope')
    budget = value['budget']
    require(set(budget) == {'capCents', 'priorLedgerCents', 'incrementalMaxCents', 'ledgerSHA256', 'pricingVerifiedAt', 'pricingURL'}, 'budget_shape')
    require(all(type(budget[k]) is int and budget[k] >= 0 for k in ('capCents', 'priorLedgerCents', 'incrementalMaxCents'))
            and budget['capCents'] == 5000 and budget['incrementalMaxCents'] > 0
            and budget['priorLedgerCents'] + budget['incrementalMaxCents'] <= 5000, 'budget_limit')
    require(isinstance(budget['ledgerSHA256'], str) and re.fullmatch('[a-f0-9]{64}', budget['ledgerSHA256'])
            and budget['pricingURL'] == 'https://render.com/pricing'
            and dt.timedelta(0) <= now - d.timestamp(budget['pricingVerifiedAt']) <= dt.timedelta(hours=1), 'budget_evidence')
    return value


def one_dispatch(source, run_id, github=d.github):
    require(isinstance(run_id, str) and re.fullmatch('[1-9][0-9]*', run_id), 'dispatch_id')
    value = github('/actions/workflows/render-backup-qualification.yml/runs?event=workflow_dispatch&per_page=100')
    runs = value['workflow_runs']
    require(type(value['total_count']) is int and value['total_count'] == 1 and isinstance(runs, list) and len(runs) == 1, 'prior_dispatch')
    run = runs[0]
    require(run['id'] == int(run_id) and run['head_sha'] == source and run['head_branch'] == 'main'
            and run['event'] == 'workflow_dispatch' and run['path'] == '.github/workflows/render-backup-qualification.yml'
            and run['run_attempt'] == 1, 'dispatch_history_identity')


def ci_ready(source, github=d.github):
    pulls = github('/commits/' + source + '/pulls?per_page=100')
    require(isinstance(pulls, list) and len(pulls) < 100 and any(
        p.get('merged_at') and p['merge_commit_sha'] == source and p['base']['ref'] == 'main'
        and p['base']['repo']['full_name'] == d.REPOSITORY for p in pulls), 'merged_source_required')
    value = github('/actions/runs?event=push&head_sha=' + source + '&per_page=100')
    runs = value['workflow_runs']
    require(isinstance(runs, list) and 0 < value['total_count'] < 100 and len(runs) == value['total_count'], 'ci_history_limit')
    latest = {}
    for run in sorted(runs, key=lambda row: (row['run_number'], row['run_attempt']), reverse=True):
        require(run['head_sha'] == source and run['head_branch'] == 'main' and run['event'] == 'push', 'ci_identity')
        latest.setdefault(run['workflow_id'], run)
    require(any(r['name'] == 'Deploy tooling' and r['path'] == d.REQUIRED_CI['Deploy tooling'] for r in latest.values()), 'tooling_ci_required')
    require(all(r['status'] == 'completed' and r['conclusion'] == 'success' for r in latest.values()), 'ci_pending_or_failed')


class State(d.Delivery):
    def __init__(self, api):
        self.api = api
    def quiet(self, role):
        if role != 'backup':
            super().quiet(role)
        # Backup events are checked explicitly before/through/after our one run.


class Exercise:
    def __init__(self, value, source, root, api, clock=d.utcnow, monotonic=time.monotonic, sleep=time.sleep, current_main=d.current_main, dispatch=one_dispatch, ci=ci_ready, resume=False):
        self.a, self.source, self.root, self.api = value, source, Path(root), api
        self.clock, self.monotonic, self.sleep, self.current_main = clock, monotonic, sleep, current_main
        self.started, self.phase = monotonic(), 'admission'
        self.dispatch, self.ci = dispatch, ci
        if resume:
            require(self.root.is_dir() and not self.root.is_symlink(), 'cleanup_directory')
        else:
            self.root.mkdir(mode=0o700, exist_ok=False)
        self.run_id = None

    def save(self, name, value):
        d.write_receipt(self.root / (name + '.json'), {'source': self.source, 'qualificationId': QUALIFICATION_ID,
                      'serviceId': SID, 'at': self.clock().isoformat(), **value})

    def saved(self, name):
        path = self.root / (name + '.json')
        if not path.exists():
            return None
        require(not path.is_symlink() and path.stat().st_size <= 65536, 'journal_shape')
        value = d.strict_json(path.read_bytes())
        require(value['source'] == self.source and value['qualificationId'] == QUALIFICATION_ID and value['serviceId'] == SID, 'journal_identity')
        return value

    def bounded(self):
        require(self.monotonic() - self.started < 900 and self.clock() < d.timestamp(self.a['expiresAt']), 'deadline')
        # Reserve >=20 minutes before the 02:30–03:30 protected backup interval.
        require(not dt.time(2, 10) <= self.clock().time().replace(tzinfo=None) <= dt.time(3, 30), 'schedule_window')

    def read(self, path):
        self.bounded()
        return self.api('GET', path)

    def events(self, role, read=None):
        rows = (read or self.read)('/services/' + d.ROLES[role][0] + '/events?limit=100')
        require(isinstance(rows, list) and len(rows) < 100, 'event_limit')
        values = {}
        for row in rows:
            event = row['event']
            require(event['serviceId'] == d.ROLES[role][0] and isinstance(event['id'], str)
                    and re.fullmatch('evt-[a-z0-9]+', event['id']) and event['id'] not in values, 'event_identity')
            values[event['id']] = event
        return values

    def snapshot(self, command, initial=False):
        records = {}
        for role, pin in self.a['roles'].items():
            def get(method, path, body=None):
                require(method == 'GET' and body is None, 'read_only_state')
                raw = self.read(path)
                if path == BASE:
                    require(raw['serviceDetails']['envSpecificDetails']['dockerCommand'] == command, 'command_drift')
                    raw = copy.deepcopy(raw)
                    raw['serviceDetails']['envSpecificDetails']['dockerCommand'] = ORIGINAL
                return raw
            check = State(get)
            state = check.state(role, pin['image'])
            require(state['config'] == pin['config'], 'configuration_drift')
            live = check.latest(role, pin['image'], pin['deployId'], pin['platform'])
            require(live['status'] == 'live', 'deploy_drift')
            events = self.events(role)
            if initial:
                if role == 'backup':
                    starts = {e['details']['cronJobRunId'] for e in events.values() if e['type'] == 'cron_job_run_started'}
                    ends = {e['details']['cronJobRunId'] for e in events.values() if e['type'] == 'cron_job_run_ended'}
                    require(starts <= ends, 'active_cron')
            else:
                baseline = self.saved('prepared')['events'][role]
                require(set(baseline) <= set(events), 'event_history_lost')
                extra = [e for key, e in events.items() if key not in baseline]
                for event in extra:
                    require(role == 'backup' and self.saved('trigger-intent') is not None
                            and event['type'] in ('cron_job_run_started', 'cron_job_run_ended'), 'unexpected_event')
                    self.bind_run(event['details']['cronJobRunId'])
            records[role] = sorted(events)
        return records

    def bind_run(self, identifier):
        require(isinstance(identifier, str) and re.fullmatch(re.escape(SID) + '-[0-9]+', identifier), 'run_id')
        old = self.saved('run-bound')
        if old:
            require(old['runId'] == identifier, 'multiple_runs')
        else:
            self.save('run-bound', {'runId': identifier})
        self.run_id = identifier

    def observation(self, cleanup=False):
        read = (lambda path: self.api('GET', path)) if cleanup else self.read
        rows = self.events('backup', read)
        intent = self.saved('trigger-intent')
        if not intent:
            return {'state': 'notTriggered', 'runId': None}
        baseline = set(self.saved('prepared')['events']['backup'])
        extra = [e for key, e in rows.items() if key not in baseline]
        require(all(e['type'] in ('cron_job_run_started', 'cron_job_run_ended') for e in extra), 'unexpected_event')
        for event in extra:
            require(d.timestamp(intent['at']) - dt.timedelta(seconds=2) <= d.timestamp(event['timestamp']) <= self.clock() + dt.timedelta(seconds=5), 'run_event_time')
            self.bind_run(event['details']['cronJobRunId'])
        bound = self.saved('run-bound')
        if not bound:
            return {'state': 'unknown', 'runId': None}
        starts = [e for e in extra if e['type'] == 'cron_job_run_started']
        ends = [e for e in extra if e['type'] == 'cron_job_run_ended']
        require(len(starts) <= 1 and len(ends) <= 1, 'run_event_duplicate')
        if not starts or not ends:
            return {'state': 'unknownActive', 'runId': bound['runId']}
        start, end = d.timestamp(starts[0]['timestamp']), d.timestamp(ends[0]['timestamp'])
        require(start <= end <= self.clock() + dt.timedelta(seconds=5) and (end-start).total_seconds() <= 660, 'run_duration')
        status = ends[0]['details']['status']
        require(status in TERMINAL, 'run_status')
        return {'state': status, 'runId': bound['runId'], 'startedAt': start.isoformat(), 'finishedAt': end.isoformat()}

    def logs(self, terminal):
        start, end = d.timestamp(terminal['startedAt']), d.timestamp(terminal['finishedAt'])
        query = urlencode({'ownerId': d.WORKSPACE, 'resource': SID, 'type': 'app', 'limit': 100, 'direction': 'forward',
                           'startTime': start.isoformat(), 'endTime': (end+dt.timedelta(seconds=2)).isoformat()})
        raw = self.read('/logs?' + query)
        require(isinstance(raw, dict) and raw.get('hasMore') is False and isinstance(raw.get('logs'), list)
                and len(raw['logs']) <= 100, 'log_bound')
        receipts, instances = [], set()
        for row in raw['logs']:
            message = row.get('message')
            require(isinstance(message, str) and len(message.encode()) <= 16384, 'log_size')
            labels = {x['name']: x['value'] for x in row['labels']}
            require(len(labels) == len(row['labels']) and labels.get('resource') == SID and labels.get('type') == 'app'
                    and start <= d.timestamp(row['timestamp']) <= end+dt.timedelta(seconds=2), 'log_attribution')
            # Only these two previously observed Render platform records may omit
            # an instance. Unknown text refuses acceptance and is never retained.
            wrappers = {'\x1b[0;34m\x1b[1m==> \x1b[0m\x1b[1mCron job run started\x1b[0m',
                        '\x1b[0;32m\x1b[1m==> \x1b[0m\x1b[1mCron job run finished successfully\x1b[0m'}
            if message in wrappers:
                require(set(labels) == {'resource', 'type'}, 'platform_wrapper_labels')
                continue
            require(message.startswith('{') and re.fullmatch(re.escape(SID) + '-[a-z0-9]{5}', labels.get('instance', '')), 'unknown_log_or_instance')
            instances.add(labels['instance'])
            item = d.strict_json(message)
            require(set(item) == RECEIPT_KEYS and item['id'] == QUALIFICATION_ID
                    and item['alreadyComplete'] is False, 'qualification_receipt')
            locator = item['manifest']; proof = item['qualification']
            require(set(locator) == {'bucket', 'key', 'versionId', 'sha256', 'size'}
                    and locator['bucket'] == self.a['backupBucket']
                    and locator['key'] == self.a['backupPrefix'] + 'qualification/' + QUALIFICATION_ID + '/manifest.json'
                    and isinstance(locator['versionId'], str) and 1 <= len(locator['versionId']) <= 1024 and locator['versionId'] != 'null'
                    and all(32 <= ord(c) < 127 for c in locator['versionId'])
                    and isinstance(locator['sha256'], str) and re.fullmatch('[a-f0-9]{64}', locator['sha256'])
                    and type(locator['size']) is int and 1 <= locator['size'] <= MAX_MANIFEST_BYTES, 'manifest_locator')
            require(set(proof) == {'snapshotAt', 'chunks', 'sourceReferences', 'pins'}
                    and max(start, d.timestamp(self.a['notBeforeSnapshot'])) <= d.timestamp(proof['snapshotAt']) <= end
                    and type(proof['chunks']) is int and 1 <= proof['chunks'] <= MAX_CHUNKS
                    and type(proof['sourceReferences']) is int and self.a['minimumSourceReferences'] <= proof['sourceReferences'] <= MAX_REFERENCES
                    and type(proof['pins']) is int, 'snapshot_proof')
            # The receipt's sizes are the proof's, and the committed pins are exactly
            # the references this run pinned first plus its chunks, segments and manifest.
            require(all(type(item[k]) is int for k in ('sourceReferences', 'dumpBytes', 'chunks', 'newReferences', 'referenceSegments'))
                    and item['chunks'] == proof['chunks'] and item['sourceReferences'] == proof['sourceReferences']
                    and 1 <= item['dumpBytes'] <= MAX_DUMP_BYTES and 1 <= item['referenceSegments'] <= min(MAX_SEGMENTS, item['sourceReferences'])
                    and 0 <= item['newReferences'] <= item['sourceReferences']
                    and proof['pins'] == item['chunks'] + item['referenceSegments'] + item['newReferences'] + 1, 'receipt_sizes')
            # A qualification run HEADs every reference: no sweep (#306).
            require(type(item['verifySeconds']) in (int, float) and 0 <= item['verifySeconds'] <= 45 * 60
                    and type(item['verifiedReferences']) is int and item['verifiedReferences'] == item['sourceReferences']
                    and type(item['sweepCycleDays']) is int and item['sweepCycleDays'] == 1, 'receipt_verification')
            receipts.append(item)
        require(len(receipts) == 1 and len(instances) == 1, 'receipt_count')
        return receipts[0]

    def cleanup(self):
        # Independent of expiry/current-main/CI: remove only our exact command.
        previous = {sig: signal.getsignal(sig) for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)}
        for sig in previous:
            signal.signal(sig, signal.SIG_IGN)
        signal.alarm(120)
        observation = {'commandRestored': False, 'runState': 'unknown', 'complete': False}
        try:
            intent = self.saved('command-intent')
            if not intent:
                observation.update(commandRestored=True, runState='notTriggered', complete=True)
                return observation
            raw = self.api('GET', BASE)
            pin = self.a['roles']['backup']
            require(raw['id'] == SID and raw['ownerId'] == d.WORKSPACE and raw['environmentId'] == d.ENVIRONMENT
                    and raw['type'] == 'cron_job' and raw['imagePath'] == pin['image'], 'cleanup_identity')
            command = raw['serviceDetails']['envSpecificDetails']['dockerCommand']
            require(command in (ORIGINAL, COMMAND), 'foreign_command')
            if command == COMMAND and not self.saved('restore-intent'):
                self.save('restore-intent', {'originalCommand': ORIGINAL})
                try:
                    self.api('PATCH', BASE, {'serviceDetails': {'envSpecificDetails': {'dockerCommand': ORIGINAL}}})
                except Exception:
                    pass  # uncertain restore is GET-only on this and every later cleanup
            current = self.api('GET', BASE)
            require(current['id'] == SID and current['ownerId'] == d.WORKSPACE and current['environmentId'] == d.ENVIRONMENT
                    and current['imagePath'] == pin['image'], 'cleanup_identity')
            observation['commandRestored'] = current['serviceDetails']['envSpecificDetails']['dockerCommand'] == ORIGINAL
            state = self.observation(cleanup=True)
            observation['runState'] = state['state']
            observation['complete'] = observation['commandRestored'] and state['state'] in TERMINAL | {'notTriggered'}
        except Exception:
            observation['diagnostic'] = 'cleanup_unresolved'
        finally:
            number = len(list(self.root.glob('cleanup-observation-*.json')))
            self.save('cleanup-observation-' + str(number), observation)
            signal.alarm(0)
            for sig, handler in previous.items():
                signal.signal(sig, handler)
        return observation

    def execute(self):
        require(not self.saved('command-intent') and not list(self.root.glob('cleanup-observation-*.json')), 'one_use')
        successful = False
        try:
            self.bounded(); self.current_main(self.source)
            self.dispatch(self.source, os.environ.get('GITHUB_RUN_ID', ''))
            self.ci(self.source)
            events = self.snapshot(ORIGINAL, initial=True)
            self.save('prepared', {'events': events, 'admission': self.a})
            self.phase = 'command'
            self.current_main(self.source); self.snapshot(ORIGINAL)
            self.save('command-intent', {'originalCommand': ORIGINAL, 'qualificationCommand': COMMAND})
            try:
                self.api('PATCH', BASE, {'serviceDetails': {'envSpecificDetails': {'dockerCommand': COMMAND}}})
            except Exception:
                # Record the known state by GET, but never continue to triggering
                # after an uncertain configuration mutation.
                self.snapshot(COMMAND)
                raise d.Refused('command_outcome_uncertain') from None
            self.snapshot(COMMAND)
            self.phase = 'trigger'
            self.current_main(self.source); self.bounded()
            self.save('trigger-intent', {'command': COMMAND})
            try:
                run = self.api('POST', RUNS, None)
            except Exception:
                self.save('trigger-response', {'outcome': 'unknown'})
            else:
                self.bind_run(run['id'])
                self.save('trigger-response', {'outcome': 'returned', 'runId': self.run_id})
            self.phase = 'observe'
            for _ in range(150):
                self.bounded()
                terminal = self.observation()
                if terminal['state'] in TERMINAL:
                    break
                self.sleep(5)
            else:
                raise d.Refused('run_deadline')
            self.save('terminal', terminal)
            self.snapshot(COMMAND)
            require(terminal['state'] == 'successful', 'run_failed')
            self.phase = 'logs'
            result = None
            for attempt in range(3):
                try:
                    result = self.logs(terminal)
                    break
                except Exception:
                    self.save('log-observation-' + str(attempt), {'accepted': False, 'diagnostic': 'receipt_unverified'})
                    if attempt < 2:
                        self.sleep(5)
            require(result is not None, 'receipt_unverified')
            self.save('qualification-receipt', {'receipt': result, 'runId': terminal['runId'], 'image': self.a['roles']['backup']['image'],
                      'platform': self.a['roles']['backup']['platform'], 'deployId': self.a['roles']['backup']['deployId']})
            self.snapshot(COMMAND)
            successful = True
        except Exception:
            self.save('failed', {'phase': self.phase, 'diagnostic': 'qualification_not_verified'})
        finally:
            cleanup = self.cleanup()
        if successful and cleanup['complete']:
            try:
                self.snapshot(ORIGINAL)
            except Exception:
                self.save('failed', {'phase': 'post_cleanup', 'diagnostic': 'qualification_not_verified'})
                return False
            self.save('complete', {'qualificationBackupVerified': True, 'commandRestored': True,
                      'fullObjectBytesVerified': False, 'recoveryVerified': False, 'rpoVerified': False, 'rtoVerified': False,
                      'tradingEnabled': False, 'backupScheduleChanged': False})
            return True
        return False


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check-admission', action='store_true')
    parser.add_argument('--cleanup', action='store_true')
    args = parser.parse_args()
    source = trusted(os.environ)
    value = d.strict_json(ADMISSION.read_bytes())
    if not args.cleanup:
        approved(value, d.utcnow()); d.current_main(source); ci_ready(source)
    if args.check_admission:
        return 0
    api = lambda method, path, body=None: d.request(method, 'https://api.render.com/v1' + path, os.environ['RENDER_API_KEY'], body)
    if args.cleanup and not DIRECTORY.exists():
        return 0
    exercise = Exercise(value, source, DIRECTORY, api, resume=args.cleanup)
    def interrupt(signum, frame):
        raise d.Refused('interrupted')
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, interrupt)
    # Per-request20s plus these process alarms bound unattended failure. Cleanup
    # gets an independent120s alarm and the workflow also invokes it always.
    signal.signal(signal.SIGALRM, interrupt)
    signal.alarm(120 if args.cleanup else 900)
    if args.cleanup:
        return 0 if exercise.cleanup()['complete'] else 1
    try:
        return 0 if exercise.execute() else 1
    finally:
        signal.alarm(0)


if __name__ == '__main__':
    try:
        sys.exit(main())
    except Exception:
        print('Backup qualification refused; inspect sanitized receipts.', file=sys.stderr)
        sys.exit(1)

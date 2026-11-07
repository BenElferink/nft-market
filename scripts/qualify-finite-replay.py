#!/usr/bin/env python3
"""One bounded, reviewed replay exercise; local fixtures are the default mode.

Binaries and source are hash-bound by a prepared manifest. Native mode requires
an exact permit hash, has no retry, and reads only the two private named-port
configurations. Neither mode changes production qualification flags.
"""
import argparse, datetime, hashlib, json, os, pathlib, re, signal, stat, subprocess, time, uuid
REPO = pathlib.Path(__file__).resolve().parents[1]
SCOPE = 'NFT-203-one-finite-replay-v1'
UTXO = 'd70e5dcd-0b39-4be5-a963-4df320f3a904'
OGMIOS = '5d3f8fec-e36b-4156-b024-cb56826759b5'
METERING_BASIS = {'meteringBasis': 'public-source-and-bounded-endpoint-checks', 'publicSourceCommit': '6ec8e2cceb8fcc17104d5e2ad2b7e1633aab6bf8', 'deployedVersionVerified': False, 'accountBillingVerified': False}
IMAGES = {'golang:1.27.3-bookworm': 'sha256:dc0963f32053e4bc451d24d87e3892d42d01021b61f093e98eb95c0352bb84b0', 'postgres:18.4-bookworm': 'sha256:882236b897e39051d2368c5ccc6cda944904723506b2dfc97f2a8f5bc9afa382'}

def require(ok):
    if not ok:
        raise ValueError('finite_replay_refused')

def read(path, bound, private=False):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as stream:
        info = os.fstat(stream.fileno())
        require(stat.S_ISREG(info.st_mode) and info.st_size <= bound)
        if private:
            require(info.st_uid == os.getuid() and stat.S_IMODE(info.st_mode) == 0o600)
        value = stream.read(bound + 1)
        require(len(value) <= bound)
        return value

def save(path, value):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, 'w') as stream:
        json.dump(value, stream, indent=2)

def credential(name, endpoint):
    path = pathlib.Path.home() / '.config' / 'aggro' / 'providers' / name
    value = json.loads(read(path, 32768, True))
    require(set(value) == {'url', 'key', 'keyHeader'} and value['url'] == endpoint and value['keyHeader'] == 'dmtr-api-key')
    key = value['key']
    require(isinstance(key, str) and 1 <= len(key) <= 8192 and all(32 < ord(c) < 127 for c in key))
    return key

def admission(args, artifact):
    raw = read(artifact / 'freeze.json', 2_000_000)
    frozen = json.loads(raw)
    require(set(frozen['files']) == {'aggro-adder', 'fixture-peer', 'finite-replay.test'} and frozen['images'] == IMAGES)
    for name, expected in frozen['files'].items():
        require(hashlib.sha256(read(artifact / name, 100_000_000)).hexdigest() == expected)
    require(frozen['sourceFiles'])
    for name, expected in frozen['sourceFiles'].items():
        path = pathlib.PurePosixPath(name)
        require(not path.is_absolute() and '..' not in path.parts and (name.startswith('backend/') or name == 'scripts/qualify-finite-replay.py'))
        require(hashlib.sha256(read(REPO / name, 16_000_000)).hexdigest() == expected)
    if not args.native:
        require(args.permit is None and args.permit_sha256 is None)
        return frozen, b''
    require(args.permit is not None and isinstance(args.permit_sha256, str) and re.fullmatch('[a-f0-9]{64}', args.permit_sha256))
    permit_raw = read(pathlib.Path(args.permit), 8192)
    require(hashlib.sha256(permit_raw).hexdigest() == args.permit_sha256)
    permit = json.loads(permit_raw)
    fields = {'scope', 'native', 'expiresAt', 'utxoResource', 'ogmiosResource', 'artifactManifestSHA256', 'tariffAdmission', 'qualificationFlagsRemainFalse', *METERING_BASIS}
    require(set(permit) == fields and permit['scope'] == SCOPE and permit['native'] is True and permit['utxoResource'] == UTXO and permit['ogmiosResource'] == OGMIOS)
    require(permit['artifactManifestSHA256'] == hashlib.sha256(raw).hexdigest() and permit['tariffAdmission'] == 'observed-free-expected-zero' and permit['qualificationFlagsRemainFalse'] is True)
    require(all(type(permit[k]) is type(v) and permit[k] == v for k, v in METERING_BASIS.items()))
    expiry = datetime.datetime.fromisoformat(permit['expiresAt'].replace('Z', '+00:00'))
    now = datetime.datetime.now(datetime.timezone.utc)
    require(expiry.tzinfo is not None and now + datetime.timedelta(seconds=90) < expiry <= now + datetime.timedelta(minutes=30))
    # Consumed before any resource/provider use. An ambiguous attempt is never
    # replayed, even if it failed before obtaining useful history.
    save(artifact / 'native-permit-used.json', {'permitSHA256': args.permit_sha256, 'consumedAt': now.isoformat()})
    projected = {k: permit[k] for k in ('scope', 'native', 'expiresAt', 'utxoResource', 'ogmiosResource')}
    payload = {'permit': projected, 'utxoKey': credential('demeter-utxorpc.json', 'https://cardano-mainnet.utxorpc-m1.demeter.run'), 'ogmiosKey': credential('demeter-ogmios.json', 'wss://cardano-mainnet-v7.ogmios-m1.dmtr.host')}
    return frozen, json.dumps(payload).encode()

def verify_observation(output, native):
    value = json.loads(read(output / 'observation.json', 2_000_000))
    for key in ('accepted', 'qualificationFlagsFalse', 'sqlBeforeAck', 'priorOriginalRecordsUnchanged'):
        require(value[key] is True)
    require(value['nativeProvider'] is native)
    for key in ('fullHistoryVerified', 'meteringVerified', 'populatedNativeRESTVerified', 'rpoRtoVerified', 'productionNaturalYieldVerified'):
        require(value[key] is False)
    require(type(value['retainedOriginalRecords']) is int and value['retainedOriginalRecords'] >= 0)
    require(value['stopCriterion'] == 'test-only-two-originals-per-turn')
    s = value['stats']
    for key, expected in {'turns': 2, 'utxoCalls': 4, 'ogmiosCalls': 8, 'upgrades': 4}.items():
        require(type(s[key]) is int and s[key] == expected)
    require(type(s['blocks']) is int and 2 <= s['blocks'] <= 4 and type(s['originalBytes']) is int and 0 < s['originalBytes'] <= 16000000)
    cp = value['checkpoints']
    def point(p):
        require(isinstance(p, dict) and set(p) == {'slot_no', 'header_hash'} and type(p['slot_no']) is int and p['slot_no'] > 0 and isinstance(p['header_hash'], str) and re.fullmatch('[a-f0-9]{64}', p['header_hash']))
    for p in cp:
        point(p)
    require(len(cp) == 2 and cp[1]['slot_no'] > cp[0]['slot_no'] > 23068793 and cp[0]['header_hash'] != cp[1]['header_hash'] and s['acknowledged'] == cp)
    require(s['opens'] == [{'slot_no': 23068793, 'header_hash': '69c44ac1dda2ec74646e4223bc804d9126f719b1c245dadc2ad65e8de1b276d7'}, cp[0]])
    originals = value['originals']
    require(len(originals) == s['blocks'])
    total = 0
    committed_heights = {}
    for i, item in enumerate(originals):
        require(item['file'] == f'original-{i:05d}.cbor')
        point(item['point'])
        require(type(item['height']) is int and item['height'] > 5406746)
        for index, checkpoint in enumerate(cp):
            if item['point'] == checkpoint:
                require(index not in committed_heights or committed_heights[index] == item['height'])
                committed_heights[index] = item['height']
        raw = read(output / item['file'], 8000000)
        require(len(raw) == item['bytes'] and hashlib.sha256(raw).hexdigest() == item['sha256'])
        total += len(raw)
    require(total == s['originalBytes'] and set(committed_heights) == {0, 1} and committed_heights[1] > committed_heights[0])
    # The source cap is at most two originals per turn. A legitimate earlier
    # yield may finish with one; each advancing commit must still be backed by
    # an original in its ordered turn, never only by the prior turn's lookahead.
    require(any(
        any(item['point'] == cp[0] for item in originals[:split]) and
        any(item['point'] == cp[1] for item in originals[split:])
        for split in (1, 2) if 1 <= len(originals) - split <= 2
    ))

def run(args):
    artifact = pathlib.Path(args.artifacts).resolve()
    frozen, payload = admission(args, artifact)
    output = pathlib.Path(args.output).resolve()
    output.mkdir(mode=0o700, exist_ok=False)
    stem = 'nft203-finite-' + uuid.uuid4().hex[:12]
    pg, worker = stem + '-pg', stem + '-worker'
    started = time.monotonic()
    deadline = started + 90
    def cli(arguments, seconds=3, cleanup=False):
        remaining = deadline - time.monotonic() - (0 if cleanup else 15)
        require(remaining > 0)
        return subprocess.run(['docker', *arguments], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=min(seconds, remaining), check=False)
    result = {'accepted': False, 'nativeProvider': args.native, 'cleanupComplete': False, 'acceptedMeteringBasis': METERING_BASIS if args.native else None, 'workerExitCode': None, 'successMarkerCount': None}
    phase = 'image_readback'
    proc = None
    def stop(*_):
        raise RuntimeError('interrupted')
    old = {s: signal.signal(s, stop) for s in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)}
    save(output / 'attempt.json', {'startedAt': datetime.datetime.now(datetime.timezone.utc).isoformat(), 'sourceRevision': frozen['sourceRevision'], 'nativeProvider': args.native, 'permitSHA256': args.permit_sha256, 'maximumTurns': 2, 'maximumProtocolRequests': 12, 'maximumOriginalBytes': 16000000, 'maximumOriginalBlocks': 4, 'stopCriterion': 'test-only-two-originals-per-turn', 'controllerDeadlineSeconds': 90, 'ownedContainers': [pg, worker], 'qualificationFlagsRemainFalse': True, 'acceptedMeteringBasis': METERING_BASIS if args.native else None})
    try:
        for image, digest in IMAGES.items():
            r = cli(['image', 'inspect', image, '--format', '{{.Id}}'])
            require(r.returncode == 0 and r.stdout.decode().strip() == digest)
        phase = 'database_create'
        require(cli(['run', '-d', '--pull=never', '--name', pg, '--network', 'bridge' if args.native else 'none', '--tmpfs', '/var/lib/postgresql:rw,size=768m', '-e', 'POSTGRES_HOST_AUTH_METHOD=trust', '-e', 'POSTGRES_DB=aggro_go_ci', 'postgres:18.4-bookworm', 'postgres', '-c', 'listen_addresses=127.0.0.1'], 5).returncode == 0)
        phase = 'database_ready'
        ready_deadline = min(time.monotonic() + 20, deadline - 60)
        while True:
            if cli(['exec', pg, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres', '-d', 'aggro_go_ci']).returncode == 0:
                break
            require(time.monotonic() < ready_deadline)
            time.sleep(.25)
        worker_seconds = int(min(68, deadline - time.monotonic() - 17))
        require(worker_seconds >= 5)
        mode = 'NFT203_FINITE_NATIVE=yes' if args.native else 'NFT203_FINITE_LOCAL=yes'
        test = '^TestFiniteReplayDiagnosticNative$' if args.native else '^TestFiniteReplay'
        command = ['docker', 'run', '--rm', '--pull=never', '--name', worker, '--network', 'container:' + pg, '-i', '-v', str(REPO) + ':/src:ro', '-v', str(artifact) + ':/qualification:ro', '-v', str(output) + ':/qualification-output', '-w', '/src/backend/internal/provider', '-e', mode, '-e', 'FINITE_REPLAY_OUTPUT=/qualification-output', '-e', 'TEST_DATABASE_URL=postgres://postgres@127.0.0.1:5432/aggro_go_ci', '-e', 'NATIVE_ADDER_BINARY=/qualification/aggro-adder', '-e', 'NATIVE_ADDER_FIXTURE_PEER=/qualification/fixture-peer', 'golang:1.27.3-bookworm', 'timeout', '-k', '2', str(worker_seconds), '/qualification/finite-replay.test', '-test.run=' + test, '-test.timeout=65s', '-test.v']
        phase = 'worker_start'
        proc = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, start_new_session=True)
        phase = 'worker_result'
        raw, _ = proc.communicate(payload, timeout=min(worker_seconds + 2, deadline - time.monotonic() - 15))
        payload = b''
        result['workerExitCode'] = proc.returncode
        require(len(raw) <= 65536)
        result['successMarkerCount'] = raw.splitlines().count(b'FINITE_REPLAY_OK')
        if not args.native:
            fd = os.open(output / 'fixture.log', os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            with os.fdopen(fd, 'wb') as f:
                f.write(raw)
        require(proc.returncode == 0 and result['successMarkerCount'] == 1)
        phase = 'observation_verify'
        verify_observation(output, args.native)
        result['accepted'] = True
    except Exception:
        result['failureCategory'] = 'finite_replay_failed_details_suppressed'
        result['failureStage'] = phase
    finally:
        payload = b''
        for sig in old:
            signal.signal(sig, signal.SIG_IGN)
        process_clean = True
        if proc is not None:
            proc.poll()  # Reap an already exited leader before group reconciliation.
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            except OSError:
                process_clean = False
            try:
                proc.wait(timeout=max(.01, min(2, deadline - time.monotonic())))
            except subprocess.TimeoutExpired:
                process_clean = False
        clean = process_clean
        for name in (worker, pg):
            try:
                cli(['rm', '-f', name], 3, True)
                r = cli(['ps', '-aq', '--filter', 'name=^/' + name + '$'], 3, True)
                if r.returncode != 0 or r.stdout.strip():
                    clean = False
            except Exception:
                clean = False
        result['cleanupComplete'] = clean
        result['elapsedSeconds'] = round(time.monotonic() - started, 6)
        result['accepted'] = result['accepted'] and clean and result['elapsedSeconds'] <= 90
        save(output / 'receipt.json', result)
        for sig, handler in old.items():
            signal.signal(sig, handler)
    print(json.dumps(result))
    return 0 if result['accepted'] else 1

if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--artifacts', required=True)
    parser.add_argument('--output', required=True)
    parser.add_argument('--native', action='store_true')
    parser.add_argument('--permit')
    parser.add_argument('--permit-sha256')
    try:
        raise SystemExit(run(parser.parse_args()))
    except Exception:
        raise SystemExit('Finite replay refused before execution; details suppressed.') from None

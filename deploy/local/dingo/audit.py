#!/usr/bin/env python3
"""Bounded static Dingo inventory receipt. Never starts Dingo or accepts the advisory."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import signal
import subprocess
import tarfile
import tempfile
import time

MAX_INPUT = 160_000_000
MAX_OUTPUT = 32_000_000
MODULE = 'github.com/blinklabs-io/dingo'
DEPRECATED = 'golang.org/x/crypto/openpgp'


def require(value, message):
    if not value:
        raise ValueError(message)


def digest(path, bound=MAX_INPUT):
    require(path.is_file() and path.stat().st_size <= bound, 'missing or oversized audit input')
    h = hashlib.sha256()
    with path.open('rb') as stream:
        while chunk := stream.read(1024 * 1024):
            h.update(chunk)
    return h.hexdigest()


def json_values(raw):
    require(len(raw) <= MAX_OUTPUT, 'JSON output exceeds bound')
    def unique_object(pairs):
        result = {}
        for key, value in pairs:
            require(key not in result, 'duplicate JSON key')
            result[key] = value
        return result

    def invalid_constant(_):
        raise ValueError('non-finite JSON number')

    decoder = json.JSONDecoder(object_pairs_hook=unique_object, parse_constant=invalid_constant)
    values, offset = [], 0
    while offset < len(raw):
        if raw[offset].isspace():
            offset += 1
            continue
        value, offset = decoder.raw_decode(raw, offset)
        values.append(value)
    return values


def isolated_env(root, modules, cache):
    # No ambient GOFLAGS/toolchain/proxy, Dingo, cloud credentials or user config.
    return {'PATH': os.defpath, 'HOME': str(root), 'TMPDIR': str(root),
            'GOENV': 'off', 'GOWORK': 'off', 'GOTOOLCHAIN': 'local',
            'GOPROXY': 'off', 'GOSUMDB': 'off', 'GOMAXPROCS': '2',
            'GOMODCACHE': str(modules), 'GOCACHE': str(cache),
            'GOVULNDB': 'https://vuln.go.dev'}


def run(args, root, label, env, cwd=None, data=None, timeout=60):
    out, err = root / (label + '.stdout'), root / (label + '.stderr')
    with tempfile.TemporaryFile() as stdin, out.open('wb') as stdout, err.open('wb') as stderr:
        if data is not None:
            require(len(data) <= MAX_OUTPUT, 'audit tool input exceeds bound')
            stdin.write(data)
            stdin.seek(0)
        process = subprocess.Popen(args, cwd=cwd, env=env, stdin=stdin,
                                   stdout=stdout, stderr=stderr, start_new_session=True)
        deadline = time.monotonic() + timeout
        try:
            while process.poll() is None:
                require(out.stat().st_size <= MAX_OUTPUT and err.stat().st_size <= MAX_OUTPUT, 'audit tool output exceeds bound')
                if time.monotonic() >= deadline:
                    raise TimeoutError('bounded static audit command timed out')
                time.sleep(0.05)
        finally:
            if process.poll() is None:
                try:
                    os.killpg(process.pid, signal.SIGTERM)
                except ProcessLookupError:
                    pass
                try:
                    process.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    try:
                        os.killpg(process.pid, signal.SIGKILL)
                    except ProcessLookupError:
                        pass
                    process.wait(timeout=3)
    require(out.stat().st_size <= MAX_OUTPUT and err.stat().st_size <= MAX_OUTPUT, 'audit tool output exceeds bound')
    return process.returncode, out.read_text(), err.read_text()


def source_matches(archive, directory, pin):
    require(archive.stat().st_size > 0 and digest(archive) == pin['sourceArchiveSHA256'], 'source archive does not match the audit pin')
    expected, total, regular_files = set(), 0, 0
    with tarfile.open(archive, 'r:gz') as tar:
        for member in tar:
            parts = Path(member.name).parts
            require(parts and parts[0] == pin['sourceArchiveRoot'] and '..' not in parts, 'unexpected source archive path')
            if member.isdir():
                continue
            require((member.isfile() or member.issym()) and 0 <= member.size <= MAX_OUTPUT, 'unsupported source archive member')
            name = str(Path(*parts[1:]))
            require(name not in expected and name != '.', 'duplicate source archive member')
            expected.add(name)
            total += member.size
            require(total <= 256_000_000 and len(expected) <= 10000, 'source archive expands beyond audit bound')
            path = directory / name
            if member.issym():
                require(path.is_symlink() and os.readlink(path) == member.linkname, 'source symlink differs from pinned archive')
                require(not Path(member.linkname).is_absolute() and path.resolve().is_relative_to(directory.resolve())
                        and path.exists(), 'source symlink escapes or has no pinned target')
                continue
            regular_files += 1
            require(not path.is_symlink() and path.is_file(), 'source tree differs from pinned archive')
            with tar.extractfile(member) as stream:
                data = stream.read(MAX_OUTPUT + 1)
            require(len(data) == member.size and hashlib.sha256(data).hexdigest() == digest(path, MAX_OUTPUT), 'source file differs from pinned archive')
    # Extra Go/module/profile files could change the import graph or build input.
    for path in directory.rglob('*'):
        require(not path.is_symlink() or str(path.relative_to(directory)) in expected, 'source tree contains an unpinned symlink')
        if path.is_file() and path.suffix in {'.go', '.mod', '.sum', '.pgo'}:
            require(str(path.relative_to(directory)) in expected, 'unreviewed source build input')
    return regular_files


def imports(raw):
    rows = {}
    for line in raw.splitlines():
        path, separator, dependencies = line.partition('\t')
        require(separator and path and path not in rows, 'incomplete or duplicate import inventory')
        rows[path] = dependencies.split()
    require(MODULE + '/cmd/dingo' in rows, 'inventory lacks the selected entrypoint')
    return rows


def summarize(build, extracted, tagged, core, scan_messages=None, scan_exit=None, text_exit=None):
    settings = {item['Key']: item['Value'] for item in build.get('Settings', [])}
    require(build.get('GoVersion') == 'go1.26.10' and settings.get('GOOS') == 'darwin' and settings.get('GOARCH') == 'arm64'
            and settings.get('CGO_ENABLED') == '0' and settings.get('-tags') == 'dingo_extra_plugins', 'unexpected pinned release build metadata')
    require(len(extracted) == 2 and extracted[0] == {'name': 'govulncheck-extract', 'version': '0.1.0'}, 'unsupported static extraction protocol')
    body = extracted[1]
    require(isinstance(body, dict), 'invalid extraction body')
    require(body.get('goVersion') == build['GoVersion'] and body.get('goos') == 'darwin' and body.get('goarch') == 'arm64'
            and body.get('path') == MODULE + '/cmd/dingo', 'extraction and executable identity differ')
    symbols = body.get('pkgSymbols')
    require(symbols is None or isinstance(symbols, list), 'invalid symbol inventory')
    require(not symbols, 'symbol inventory is available: repeat reachability triage instead of applying fallback disposition')
    require(any(m.get('Path') == 'golang.org/x/crypto' and m.get('Version') == 'v0.58.0' for m in body.get('modules', [])), 'expected module inventory missing')
    for graph in (tagged, core):
        require(not any(p == DEPRECATED or p.startswith(DEPRECATED + '/') for p in graph), 'deprecated OpenPGP source import needs review')
    require('github.com/getsops/sops/v3' in tagged and 'github.com/getsops/sops/v3' not in core, 'source feature inventory differs')
    require(scan_messages is None or all(isinstance(m, dict) for m in scan_messages), 'invalid scan message')
    findings = [] if scan_messages is None else [m['finding'] for m in scan_messages if 'finding' in m]
    if scan_messages is not None:
        require(scan_exit == 0 and any(m.get('config', {}).get('scan_mode') == 'binary' for m in scan_messages), 'binary JSON scan incomplete')
        require({f.get('osv') for f in findings} == {'GO-2026-5932'} and text_exit == 3, 'changed advisory inventory needs a new review')
    return {'status': 'inventory-risk-disposition-recorded', 'verdict': 'needs_review',
            'binaryAuditClean': False, 'productionReady': False, 'advisorySuppressed': False,
            'binaryPrecision': 'module-inventory-fallback', 'binarySymbolInventoryAvailable': False,
            'binaryAffectedPackagePresence': None, 'binaryCallReachability': None,
            'localDisposition': 'disposable-local-profile-only',
            'permittedUseConditions': ['Badger/SQLite only', 'new disposable state', 'loopback and no peers', 'no KMS/SOPS configuration or real secrets'],
            'releaseBuild': build, 'moduleCount': len(body['modules']),
            'sourceInventories': {'releaseTags': {'packages': len(tagged), 'deprecatedOpenpgp': [],
                                                  'protonMailPackages': sum(p.startswith('github.com/ProtonMail/go-crypto/openpgp') for p in tagged)},
                                  'coreTags': {'packages': len(core), 'deprecatedOpenpgp': [], 'sopsPresent': False}},
            'binaryScan': {'performed': scan_messages is not None, 'jsonExitCode': scan_exit, 'offlineTextExitCode': text_exit,
                           'findingIDs': sorted({f['osv'] for f in findings}), 'findingRecords': len(findings), 'findings': findings,
                           'scannerConfig': next((m['config'] for m in scan_messages or [] if 'config' in m), None)},
            'limits': ['No source call-graph scanner pass; prior ten-minute timeout remains no result',
                       'Go1.27.3 import inventory is not a Go1.26.10 executable rebuild',
                       'Dirty release and PGO metadata prevent reproducible clean-source proof',
                       'No Dingo, KMS/SOPS, production, live provider or exploit execution']}


def collect(args, root):
    pin = json.loads(Path(__file__).with_name('pin.json').read_text())
    policy = json.loads(Path(__file__).with_name('audit-pin.json').read_text())
    require(args.binary.stat().st_size > 0 and args.archive.stat().st_size > 0
            and digest(args.binary) == pin['binarySHA256'] and digest(args.archive) == pin['archiveSHA256'], 'release artifact checksum mismatch')
    require(digest(args.govulncheck) == policy['scannerBinarySHA256'], 'scanner executable does not match the reviewed local build')
    count = source_matches(args.source_archive, args.source, policy)
    scanner_source = args.modules / ('golang.org/x/vuln@' + policy['scannerVersion'])
    sumfile = args.modules / ('cache/download/golang.org/x/vuln/@v/' + policy['scannerVersion'] + '.ziphash')
    require(sumfile.read_text().strip() == policy['scannerModuleSum'], 'scanner source module checksum differs')
    for name, sha in policy['scannerSourceSHA256'].items():
        require(digest(scanner_source / name) == sha, 'scanner fallback implementation differs')
    env = isolated_env(root, args.modules, args.cache)
    code, version, _ = run([str(args.go), 'version'], root, 'go-version', env, timeout=10)
    require(code == 0 and version.split()[2] == policy['analysisGoVersion'], 'analysis Go toolchain differs')
    code, raw, _ = run([str(args.go), 'version', '-m', '-json', str(args.binary)], root, 'buildinfo', env, timeout=10)
    require(code == 0, 'release build information unavailable')
    build = json.loads(raw)
    settings = {v['Key']: v['Value'] for v in build.get('Settings', [])}
    require(settings.get('vcs.revision') == pin['commit'] and settings.get('vcs.modified') == 'true', 'release revision or dirty-source evidence differs')
    code, raw, _ = run([str(args.govulncheck), '-mode=extract', str(args.binary)], root, 'extract', env, timeout=30)
    require(code == 0, 'static binary extraction unavailable')
    extracted = json_values(raw)
    graphs, inventory_hashes = [], {}
    for label, tags in (('tagged', 'dingo_extra_plugins'), ('core', '')):
        target_env = dict(env, GOOS='darwin', GOARCH='arm64', CGO_ENABLED='0')
        code, raw, _ = run([str(args.go), 'list', '-mod=readonly', '-deps', '-tags=' + tags, '-f', '{{.ImportPath}}\t{{join .Imports " "}}', './cmd/dingo'], root, label, target_env, cwd=args.source)
        require(code == 0, 'bounded offline import inventory failed')
        graphs.append(imports(raw))
        inventory_hashes[label] = hashlib.sha256(raw.encode()).hexdigest()
    scan, scan_code, text_code = None, None, None
    if args.scan_binary:
        scan_code, raw, _ = run([str(args.govulncheck), '-mode=binary', '-json', str(args.binary)], root, 'binary-scan', env)
        scan = json_values(raw)
        text_code, _, _ = run([str(args.govulncheck), '-mode=convert', '-format=text'], root, 'binary-text', env, data=raw.encode(), timeout=10)
    result = summarize(build, extracted, *graphs, scan, scan_code, text_code)
    require(digest(args.binary) == pin['binarySHA256'], 'release artifact changed during inspection')
    result.update(schemaVersion=1, recordedAt=datetime.now(timezone.utc).isoformat(), advisory=policy['advisory'], release=pin['release'], expectedSourceRevision=pin['commit'],
                  binarySHA256=pin['binarySHA256'], archiveSHA256=pin['archiveSHA256'], sourceArchiveSHA256=policy['sourceArchiveSHA256'],
                  matchedSourceFiles=count, scannerSourceVersion=policy['scannerVersion'], scannerModuleSum=policy['scannerModuleSum'],
                  scannerBinarySHA256=digest(args.govulncheck), analysisGoVersion=policy['analysisGoVersion'], sourceInventorySHA256=inventory_hashes,
                  applicationExecuted=False, moduleResolutionMode='readonly/offline')
    return result


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ('binary', 'archive', 'source', 'source-archive', 'go', 'govulncheck', 'modules', 'cache', 'receipt'):
        parser.add_argument('--' + name, required=True, type=lambda p: Path(p).resolve())
    parser.add_argument('--scan-binary', action='store_true', help='explicit official public vulnerability-database refresh; no node/provider calls')
    args = parser.parse_args(argv)
    require(not args.receipt.exists(), 'receipt must be new')
    with tempfile.TemporaryDirectory(prefix='dingo-static-audit-') as tmp:
        result = collect(args, Path(tmp))
    with args.receipt.open('x') as stream:
        json.dump(result, stream, indent=2, sort_keys=True, allow_nan=False)
        stream.write('\n')
    print(json.dumps({'status': result['status'], 'binaryAuditClean': False, 'receipt': str(args.receipt)}))
    # A recorded local disposition never turns an unresolved advisory into exit0.
    return 3


if __name__ == '__main__':
    try:
        raise SystemExit(main())
    except ValueError as error:
        print('Static Dingo audit incomplete: ' + str(error) + '; no clean or production-safe result.', file=__import__('sys').stderr)
        raise SystemExit(1)
    except (OSError, TimeoutError, KeyError, TypeError, IndexError, tarfile.TarError):
        print('Static Dingo audit evidence incomplete; no clean or production-safe result.', file=__import__('sys').stderr)
        raise SystemExit(1)

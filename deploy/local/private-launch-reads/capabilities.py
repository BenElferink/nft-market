#!/usr/bin/env python3
"""Fixed local, credential-free capability smoke; never makes a network request."""
import fcntl
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import ssl
import stat
import subprocess
import sys
import tempfile

DRIVER_SHA256 = '31dd09a5612ffdec6d3e8bf47f567fb7e6a84528b228f9a2b3ef8a7dea606440'
MEMORY_BYTES = 256 * 1024 * 1024
PIDS = 32


def need(condition, category):
    if not condition:
        raise ValueError(category)


def checked_driver(path):
    path = Path(path)
    need(not path.is_symlink() and path.is_file(), 'driver-file-required')
    raw = path.read_bytes()
    need(len(raw) <= 131072 and hashlib.sha256(raw).hexdigest() == DRIVER_SHA256, 'driver-hash-mismatch')
    spec = importlib.util.spec_from_file_location('private_read_driver', path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def inspect_runtime(driver_path=Path('/app/run-private-launch-reads.py')):
    driver = checked_driver(driver_path)
    # Repeat the reviewed guard before the TLS factory can honor SSLKEYLOGFILE.
    driver.reject_tls_keylogging()
    context = ssl.create_default_context()
    need(context.check_hostname and context.verify_mode == ssl.CERT_REQUIRED and
         not getattr(context, 'keylog_filename', None), 'tls-verification-or-keylogging')
    roots = context.cert_store_stats()['x509_ca']
    need(roots > 0, 'trusted-roots-missing')
    need(os.getuid() == os.getgid() == 65532, 'nonroot-identity-mismatch')
    need(os.statvfs('/').f_flag & os.ST_RDONLY, 'root-filesystem-not-readonly')
    memory = Path('/sys/fs/cgroup/memory.max').read_text().strip()
    pids = Path('/sys/fs/cgroup/pids.max').read_text().strip()
    quota, period = Path('/sys/fs/cgroup/cpu.max').read_text().split()
    need(memory == str(MEMORY_BYTES) and pids == str(PIDS) and quota.isdecimal() and period.isdecimal() and
         int(quota) * 4 == int(period), 'cgroup-resource-mismatch')
    # A regular read-only descriptor is necessary for a later operator-owned
    # credential lifecycle; this fixture contains no JWT or credential bytes.
    with tempfile.TemporaryDirectory(prefix='nft291-', dir='/tmp') as temporary:
        path = Path(temporary) / 'plain-fixture'
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, 'wb') as stream:
            stream.write(b'plain local capability fixture')
        fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
        try:
            info = os.fstat(fd)
            need(stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid() and stat.S_IMODE(info.st_mode) == 0o600 and
                 fcntl.fcntl(fd, fcntl.F_GETFL) & os.O_ACCMODE == os.O_RDONLY, 'regular-readonly-fd-unavailable')
        finally:
            os.close(fd)
    help_result = subprocess.run([sys.executable, '-I', '-B', '-u', str(driver_path), '--help'],
                                 stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=5)
    need(help_result.returncode == 0 and not help_result.stderr and len(help_result.stdout) <= 8192 and
         b'--packet' in help_result.stdout, 'default-help-failed')
    return {'kind': 'LocalPrivateReadRuntimeCapabilities', 'driverSha256': DRIVER_SHA256,
            'pythonVersion': sys.version.split()[0], 'opensslVersion': ssl.OPENSSL_VERSION,
            'uid': os.getuid(), 'gid': os.getgid(), 'rootFilesystemReadonly': True,
            'trustedCaCount': roots, 'tlsVerificationEnabled': True, 'tlsKeyLoggingDisabled': True,
            'regularReadonlyFdSupported': True, 'defaultHelpExitCode': 0,
            'defaultHelpSha256': hashlib.sha256(help_result.stdout).hexdigest(),
            'cgroup': {'memoryBytes': int(memory), 'pids': int(pids), 'cpuQuota': int(quota), 'cpuPeriod': int(period)},
            'tokensRead': False, 'httpOrProviderRequests': False, 'qualificationPassed': False}


def main():
    try:
        result = inspect_runtime()
    except Exception:
        print(json.dumps({'kind': 'LocalPrivateReadRuntimeCapabilities', 'passed': False,
                          'failureCategory': 'capability-check-failed', 'qualificationPassed': False}))
        return 1
    result['passed'] = True
    print(json.dumps(result, sort_keys=True))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())

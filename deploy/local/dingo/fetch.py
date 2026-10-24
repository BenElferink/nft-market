#!/usr/bin/env python3
"""Fetch only the pinned, checksum-verified macOS ARM64 qualification binary."""
import argparse
import hashlib
import io
import json
from pathlib import Path
import tarfile
import urllib.request


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path, help="new disposable directory")
    args = parser.parse_args()
    pin = json.loads(Path(__file__).with_name("pin.json").read_text())
    # Read a fixed public release, never a caller-supplied URL. Bound download
    # and extraction; do not extract paths, links, metadata or other members.
    with urllib.request.urlopen(pin["archiveURL"], timeout=60) as response:
        archive = response.read(160_000_001)
    if len(archive) > 160_000_000:
        raise ValueError("release archive exceeds download bound")
    if hashlib.sha256(archive).hexdigest() != pin["archiveSHA256"]:
        raise ValueError("release archive SHA-256 mismatch")
    with tarfile.open(fileobj=io.BytesIO(archive), mode="r:gz") as tar:
        member = tar.getmember("dingo")
        if not member.isfile() or not 0 < member.size <= 160_000_000:
            raise ValueError("release binary must be a bounded regular file")
        with tar.extractfile(member) as source:
            binary = source.read(160_000_001)
    if hashlib.sha256(binary).hexdigest() != pin["binarySHA256"]:
        raise ValueError("release binary SHA-256 mismatch")
    args.directory.mkdir(mode=0o700, parents=False, exist_ok=False)
    dest = args.directory / "dingo"
    with dest.open("xb") as target:
        target.write(binary)
    dest.chmod(0o700)
    print(dest.resolve())


if __name__ == "__main__":
    main()

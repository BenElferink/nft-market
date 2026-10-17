#!/usr/bin/env python3
"""Opt-in, real BuildKit regression check for the backend module/build caches.

Requires a running Docker daemon, Buildx, and network access for the first
module download. Runs only local builds; never pushes images or alters source.
Example: python3 deploy/gke/tools/verify_docker_cache.py --output-dir /tmp/nft-79
"""

import argparse
import io
import json
import os
import re
import shutil
import signal
import struct
import subprocess
import tarfile
import tempfile
import time
import uuid
from pathlib import Path


DOWNLOAD = "RUN --mount=type=cache,target=/go/pkg/mod go mod download"
COMPILE = "RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build"
PLATFORMS = {"amd64": 62, "arm64": 183}


def run(argv, log, timeout):
    started = time.monotonic()
    with log.open("w") as stream:
        process = subprocess.Popen(argv, stdout=stream, stderr=subprocess.STDOUT, start_new_session=True)
        try:
            code = process.wait(timeout=timeout)
        except subprocess.TimeoutExpired as exc:
            os.killpg(process.pid, signal.SIGTERM)
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                os.killpg(process.pid, signal.SIGKILL)
                process.wait()
            raise RuntimeError(f"Timed out after {timeout}s: {' '.join(argv[:4])}; see {log}") from exc
    return code, round(time.monotonic() - started, 2)


def step_times(log):
    names = {}
    durations = {}
    with log.open(errors="replace") as stream:
        for line in stream:
            match = re.match(r"#(\d+) \[build \d+/\d+\] RUN (.+)", line)
            if match:
                names[match[1]] = "download" if "go mod download" in match[2] else "compile" if "go build" in match[2] else "other"
            match = re.match(r"#(\d+) exporting to oci image format", line)
            if match:
                names[match[1]] = "export"
            match = re.match(r"#(\d+) DONE ([\d.]+)s", line)
            if match and names.get(match[1]) in {"download", "compile", "export"}:
                durations[names[match[1]]] = float(match[2])
            match = re.match(r"#(\d+) CACHED", line)
            if match and names.get(match[1]) in {"download", "compile", "export"}:
                durations[names[match[1]]] = 0.0
    return durations


def compile_count(log):
    with log.open(errors="replace") as stream:
        return sum(bool(re.search(r"/compile(?: |$)", line)) for line in stream)


def safe_snapshot(root, context):
    """Use the release build exclusions and reject links before copying files."""
    ignored = shutil.ignore_patterns(".git", "node_modules", ".next", ".env*", "*.pem", "*.key")
    source = root / "backend"
    if source.is_symlink():
        raise RuntimeError("Backend build context cannot contain symlinks")
    for directory, dirs, names in os.walk(source, followlinks=False):
        skipped = ignored(directory, dirs + names)
        for name in dirs + names:
            if name not in skipped and (Path(directory) / name).is_symlink():
                raise RuntimeError("Backend build context cannot contain symlinks")
        dirs[:] = [name for name in dirs if name not in skipped]
    dockerignore = root / ".dockerignore"
    if dockerignore.is_symlink():
        raise RuntimeError("Docker ignore file cannot be a symlink")
    shutil.copytree(source, context / "backend", ignore=ignored, symlinks=True)
    for directory, dirs, names in os.walk(context / "backend", followlinks=False):
        if any((Path(directory) / name).is_symlink() for name in dirs + names):
            raise RuntimeError("Backend snapshot cannot contain symlinks")
    if dockerignore.exists():
        shutil.copy2(dockerignore, context / ".dockerignore")


def build_command(builder, platform, dockerfile, artifact, context, cache_key):
    # A changed build arg reruns both RUN steps without clearing cache mounts.
    return ["docker", "buildx", "build", "--builder", builder, "--platform", platform,
            "--progress=plain", "--provenance=false", "--sbom=false",
            "--build-arg", f"CACHE_VERIFY_RUN={cache_key}", "--file", str(dockerfile),
            "--target", "public-api", "--output", f"type=oci,dest={artifact}", str(context)]


def read_oci(path, machine):
    with tarfile.open(path) as archive:
        def blob(digest):
            return archive.extractfile("blobs/sha256/" + digest.removeprefix("sha256:")).read()

        index = json.loads(archive.extractfile("index.json").read())
        assert len(index["manifests"]) == 1, "Expected one platform manifest"
        manifest = json.loads(blob(index["manifests"][0]["digest"]))
        config = json.loads(blob(manifest["config"]["digest"]))
        assert config["architecture"] == machine and config["os"] == "linux"
        image = config["config"]
        assert image["User"] == "65532:65532"
        assert image["Entrypoint"] == ["/backend"] and image["Cmd"] == ["api"]
        assert image["ExposedPorts"] == {"8080/tcp": {}}
        files = {}
        unexpected = set()
        binary = None
        for item in manifest["layers"]:
            with tarfile.open(fileobj=io.BytesIO(blob(item["digest"])), mode="r:*") as layer:
                for member in layer:
                    name = member.name.lstrip("./")
                    if member.isdir():
                        continue
                    if not member.isfile():
                        unexpected.add(name)
                        continue
                    files[name] = member
                    if name == "backend":
                        binary = layer.extractfile(member).read()
        assert not unexpected, f"Unexpected runtime entries: {unexpected}"
        assert set(files) == {"backend", "etc/ssl/certs/ca-certificates.crt"}, files.keys()
    assert binary is not None
    assert binary[:4] == b"\x7fELF" and binary[4] == 2 and binary[5] == 1
    assert struct.unpack_from("<H", binary, 18)[0] == PLATFORMS[machine]
    # No ELF interpreter means the CGO=0 binary can start in scratch.
    phoff = struct.unpack_from("<Q", binary, 32)[0]
    phentsize = struct.unpack_from("<H", binary, 54)[0]
    phnum = struct.unpack_from("<H", binary, 56)[0]
    assert all(struct.unpack_from("<I", binary, phoff + n * phentsize)[0] != 3 for n in range(phnum))
    return {"architecture": machine, "files": sorted(files), "user": image["User"], "cmd": image["Cmd"]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo-root", type=Path, default=Path(__file__).resolve().parents[3])
    parser.add_argument("--output-dir", type=Path, required=True)
    parser.add_argument("--timeout", type=int, default=1800, help="Seconds per Docker command")
    args = parser.parse_args()
    if not 1 <= args.timeout <= 86400:
        parser.error("--timeout must be between 1 and 86400 seconds")
    root = args.repo_root.resolve()
    output = args.output_dir.resolve()
    output.mkdir(parents=True, exist_ok=True)
    source = (root / "backend/Dockerfile").read_text()
    if source.count(DOWNLOAD) != 1 or source.count(COMPILE) != 1:
        raise RuntimeError("Dockerfile cache instructions changed; update this verification harness")
    builder = "nft79-" + uuid.uuid4().hex[:12]
    results = {}
    with tempfile.TemporaryDirectory(prefix="nft79-context-") as directory:
        context = Path(directory)
        safe_snapshot(root, context)
        # The test Dockerfile retains the release stages and command. Only the
        # compile step is made offline and verbose so cache behavior is visible.
        instrumented = source.replace("go build -trimpath", "GOPROXY=off go build -x -trimpath")
        instrumented = instrumented.replace("RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build", "RUN --network=none --mount=type=cache,target=/go/pkg/mod,id=" + builder + "-mod --mount=type=cache,target=/root/.cache/go-build,id=" + builder + "-build")
        instrumented = instrumented.replace(DOWNLOAD, "RUN --mount=type=cache,target=/go/pkg/mod,id=" + builder + "-mod go mod download")
        instrumented = instrumented.replace("RUN --mount=type=cache,target=/go/pkg/mod,id=" + builder + "-mod go mod download", "ARG CACHE_VERIFY_RUN\nRUN --mount=type=cache,target=/go/pkg/mod,id=" + builder + "-mod : \"$CACHE_VERIFY_RUN\" && go mod download")
        instrumented = instrumented.replace(" CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH", " : \"$CACHE_VERIFY_RUN\" && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH")
        (context / "backend/Dockerfile").write_text(instrumented)
        created = False
        try:
            print(f"Creating temporary Buildx builder {builder}", flush=True)
            code, _ = run(["docker", "buildx", "create", "--name", builder, "--driver", "docker-container"], output / "builder-create.log", args.timeout)
            if code:
                raise RuntimeError("Could not create temporary Buildx builder; see builder-create.log")
            created = True
            for arch in PLATFORMS:
                platform = "linux/" + arch
                for phase in ("cold", "warm", "changed"):
                    print(f"Starting {arch} {phase} build; log: {output / f'{arch}-{phase}.log'}", flush=True)
                    if phase == "changed":
                        main_go = context / "backend/cmd/backend/main.go"
                        main_go.write_text(main_go.read_text() + "\n// Cache regression source change.\n")
                    artifact = output / f"{arch}-{phase}.oci.tar"
                    cache_key = f"{arch}-warm" if phase == "changed" else f"{arch}-{phase}"
                    argv = build_command(builder, platform, context / "backend/Dockerfile", artifact, context, cache_key)
                    build_log = output / f"{arch}-{phase}.log"
                    code, wall = run(argv, build_log, args.timeout)
                    if code:
                        raise RuntimeError(f"{arch} {phase} build failed; see {arch}-{phase}.log")
                    durations = step_times(build_log)
                    if set(durations) != {"download", "compile", "export"}:
                        raise RuntimeError(f"Missing phase timing in {arch}-{phase}.log: {durations}")
                    count = compile_count(build_log)
                    results[f"{arch}-{phase}"] = {"wallSeconds": wall, "phaseSeconds": durations,
                                                   "compileCommands": count, "image": read_oci(artifact, arch)}
                    print(f"Finished {arch} {phase}: {wall}s wall, {count} compile commands, phases {durations}", flush=True)
                cold = results[f"{arch}-cold"]["compileCommands"]
                warm = results[f"{arch}-warm"]["compileCommands"]
                changed = results[f"{arch}-changed"]["compileCommands"]
                if cold <= 0 or warm != 0 or changed <= 0:
                    raise RuntimeError(f"Unexpected {arch} compiler activity: cold={cold}, warm={warm}, changed={changed}")
                # Demonstrate that the old missing mount fails with the same
                # offline compile check even after the download cache is hot.
                control = instrumented.replace("RUN --network=none --mount=type=cache,target=/go/pkg/mod,id=" + builder + "-mod ", "RUN --network=none ")
                (context / "backend/Dockerfile").write_text(control)
                argv = build_command(builder, platform, context / "backend/Dockerfile", output / f"{arch}-control.oci.tar", context, f"{arch}-warm")
                control_log = output / f"{arch}-control.log"
                print(f"Starting {arch} missing-mount negative control; log: {control_log}", flush=True)
                code, wall = run(argv, control_log, args.timeout)
                with control_log.open(errors="replace") as stream:
                    module_error = any(re.search(r"(module lookup disabled|network is unreachable|network is disabled|dial tcp|no required module provides package)", line, re.IGNORECASE) for line in stream)
                if code == 0 or not module_error:
                    raise RuntimeError(f"Expected missing-mount module failure for {arch}; see {arch}-control.log")
                results[f"{arch}-control"] = {"expectedFailure": True, "wallSeconds": wall, "phaseSeconds": step_times(control_log)}
                print(f"Finished {arch} negative control: expected module failure in {wall}s", flush=True)
                (context / "backend/Dockerfile").write_text(instrumented)
        finally:
            if created:
                try:
                    code, _ = run(["docker", "buildx", "rm", builder], output / "builder-remove.log", args.timeout)
                    if code:
                        print(f"WARNING: remove temporary builder {builder} manually; see builder-remove.log", flush=True)
                except Exception as error:
                    print(f"WARNING: remove temporary builder {builder} manually: {error}", flush=True)
    (output / "results.json").write_text(json.dumps(results, indent=2) + "\n")
    print(json.dumps(results, indent=2))


if __name__ == "__main__":
    main()

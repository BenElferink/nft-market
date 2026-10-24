#!/usr/bin/env python3
"""Bounded actual Dingo devnet checks; no provider credentials or wallet signing."""
import argparse
import base64
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

MAX_RESPONSE = 8_000_000
PORTS = (3000, 3001, 3002, 8080, 9090, 12798, 1442)
HTTP = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def request(port, path, body=None, method=None, headers=None):
    # The target is fixed loopback. Never use ambient proxy/provider settings.
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(
        f"http://127.0.0.1:{port}{path}", data=data, method=method,
        headers={"Content-Type": "application/json", "Connect-Protocol-Version": "1", **(headers or {})})
    try:
        response = HTTP.open(req, timeout=4)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        raw = response.read(MAX_RESPONSE + 1)
        require(len(raw) <= MAX_RESPONSE, "local response exceeded bound")
        return response.code, json.loads(raw)


def rpc(version, service, method, body):
    return request(9090, f"/utxorpc.{version}.{service}/{method}", body)


def ready(process, timeout=80):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        require(process.poll() is None, "Dingo exited before readiness")
        try:
            status, tip = request(3000, "/api/v0/blocks/latest")
            if status == 200 and len(tip.get("hash", "")) == 64:
                return tip
        except (OSError, ValueError):
            pass
        time.sleep(0.5)
    raise TimeoutError("Dingo did not forge a local block within readiness bound")


def start(binary, root, log_name, bootstrap=False):
    # Only a new private temporary root is ever passed to Dingo. The devnet
    # command materializes bundled public TEST keys and suppresses all peers.
    command = [str(binary), "devnet", "--data-dir", str(root / "state")] if bootstrap else [str(binary), "--config", str(root / "state/dingo.yaml")]
    env = {key: os.environ[key] for key in ("PATH", "HOME", "TMPDIR") if key in os.environ}
    log = (root / log_name).open("wb")
    try:
        process = subprocess.Popen(command, cwd=root, env=env, stdout=log, stderr=log, start_new_session=True)
    finally:
        log.close()
    # Upstream devnet puts its node child in a separate process group.
    # Match only our exact executable/config command in this unique temp root,
    # so cleanup can also find that owned child after the wrapper exits.
    process.dingo_child_command = " ".join([str(binary), "--config", str(root / "state/dingo.yaml")]) if bootstrap else None
    return process


def process_snapshot():
    # Read process identities locally; never print unrelated command lines.
    raw = subprocess.check_output(
        ["/bin/ps", "-Aww", "-o", "pid=,pgid=,stat=,command="],
        text=True, timeout=3)
    result = []
    for line in raw.splitlines():
        fields = line.strip().split(None, 3)
        if len(fields) == 4:
            pid, group, state, command = fields
            if "Z" not in state:
                result.append((int(pid), int(group), command))
    return result


def signal_group(group, sig):
    try:
        os.killpg(group, sig)
    except ProcessLookupError:
        pass


def stop(process, timeout=40):
    groups = {process.pid} if process.poll() is None else set()
    signaled = set()
    deadline = time.monotonic() + timeout
    forced = False
    while True:
        snapshot = process_snapshot()
        child_command = getattr(process, "dingo_child_command", None)
        for pid, group, command in snapshot:
            if child_command and command == child_command:
                require(group in (pid, process.pid), "unexpected owned node process group")
                groups.add(group)
        require(os.getpgrp() not in groups, "refusing to signal the runner process group")
        live = {group for _, group, _ in snapshot if group in groups}
        for group in live - signaled:
            signal_group(group, signal.SIGTERM)
            signaled.add(group)
        process.poll()  # Reap an exited wrapper while still tracking its child.
        if not live:
            break
        if time.monotonic() >= deadline:
            forced = True
            for group in live:
                signal_group(group, signal.SIGKILL)
            process.wait(timeout=5)
            cleanup_deadline = time.monotonic() + 5
            while any(group in groups for _, group, _ in process_snapshot()):
                if time.monotonic() >= cleanup_deadline:
                    raise TimeoutError("owned Dingo process survived forced cleanup")
                time.sleep(0.1)
            break
        time.sleep(0.1)
    process.wait(timeout=5)
    if forced:
        raise TimeoutError("Dingo exceeded graceful shutdown bound; owned groups killed")
    require(process.returncode == 0, f"Dingo exit status {process.returncode}")


def preflight():
    # Fail on a conflict instead of probing or terminating an existing service.
    for port in PORTS:
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", port))


def fetch_block(version, tip):
    ref = {"slot": str(tip["slot"]), "hash": base64.b64encode(bytes.fromhex(tip["hash"])).decode()}
    status, result = rpc(version, "sync.SyncService", "FetchBlock", {"ref": [ref]})
    require(status == 200 and len(result.get("block", [])) == 1, f"{version} FetchBlock failed")
    block = result["block"][0]
    require(block.get("nativeBytes"), f"{version} omitted original block bytes")
    return block


def read_utxo(version, item):
    ref = {"hash": base64.b64encode(bytes.fromhex(item["tx_hash"])).decode(), "index": item["output_index"]}
    status, result = rpc(version, "query.QueryService", "ReadUtxos", {"keys": [ref]})
    require(status == 200 and len(result.get("items", [])) == 1, f"{version} ReadUtxos failed")
    found = result["items"][0]
    require(found.get("nativeBytes"), f"{version} omitted UTxO CBOR")
    require(found.get("txoRef", {}).get("hash") == ref["hash"] and found.get("txoRef", {}).get("index", 0) == ref["index"], "UTxO response changed outref")
    return found


def qualify(binary):
    pin = json.loads(Path(__file__).with_name("pin.json").read_text())
    require(binary.is_file(), "binary missing")
    require(hashlib.sha256(binary.read_bytes()).hexdigest() == pin["binarySHA256"], "binary does not match qualified pin")
    version = subprocess.check_output([str(binary), "version"], text=True, timeout=5).strip()
    require(version == "v0.87.1 (commit 8d37964)", "unexpected Dingo version")
    preflight()
    with tempfile.TemporaryDirectory(prefix="aggro-dingo-local-") as tmp:
        root = Path(tmp).resolve()
        process = start(binary, root, "first.log", bootstrap=True)
        try:
            tip = ready(process)
            state = root / "state"
            genesis = json.loads((state / "cardano/shelley-genesis.json").read_text())
            require(genesis["networkMagic"] == 42 and genesis["networkId"] == "Testnet", "wrong private-network identity")
            address = (state / "cardano/keys/faucet.addr").read_text().strip()
            status, utxos = request(3000, f"/api/v0/addresses/{address}/utxos")
            require(status == 200 and len(utxos) == 1, "missing deterministic faucet UTxO")
            require(utxos[0]["amount"] == [{"unit": "lovelace", "quantity": "900000000000"}], "genesis Value mismatch")
            require(utxos[0]["data_hash"] is None and utxos[0]["inline_datum"] is None, "missing datum must remain null")
            blocks = {v: fetch_block(v, tip) for v in ("v1alpha", "v1beta")}
            outputs = {v: read_utxo(v, utxos[0]) for v in ("v1alpha", "v1beta")}
            require(outputs["v1alpha"]["nativeBytes"] == outputs["v1beta"]["nativeBytes"], "UTxO byte mismatch between API versions")
            outcomes = {}
            for ver in ("v1alpha", "v1beta"):
                for method in ("EvalTx", "SubmitTx"):
                    status, result = rpc(ver, "submit.SubmitService", method, {"tx": {"raw": "/w=="}})
                    require(status >= 400 and "ref" not in result and "report" not in result, f"malformed {method} accepted")
                    outcomes[f"{ver}.{method}"] = {"status": status, "code": result.get("code")}
        finally:
            stop(process)
        # The original private-network config keeps network magic 42, test
        # forging keys and zero peers. Change only local listener selection.
        config = state / "dingo.yaml"
        config.write_text(config.read_text() + "\nmetricsPort: 0\nsocketPath: " + json.dumps(str(root / "node.socket")) + "\nplugins:\n  api:\n    blockfrost:\n      provider: builtin\n      config: {port: 3000}\n    utxorpc:\n      provider: builtin\n      config: {port: 9090}\n    kupo:\n      provider: builtin\n      config: {port: 1442}\n    mesh:\n      provider: builtin\n      config: {port: 0}\n    mcp:\n      provider: builtin\n      config: {port: 0}\n")
        process = start(binary, root, "restart.log")
        try:
            restarted_tip = ready(process)
            status, retained = request(3000, f"/api/v0/blocks/{tip['hash']}")
            require(status == 200 and retained["hash"] == tip["hash"], "restart lost saved block")
            require(int(restarted_tip["slot"]) >= int(tip["slot"]), "restart regressed tip")
            for ver in blocks:
                require(fetch_block(ver, tip)["nativeBytes"] == blocks[ver]["nativeBytes"], "restart changed original bytes")
                require(read_utxo(ver, utxos[0])["nativeBytes"] == outputs[ver]["nativeBytes"], "restart changed UTxO bytes")
            status, matches = request(1442, f"/matches/{address}?unspent", headers={"Accept": "application/json;asset-quantity=string"})
            require(status == 200 and len(matches) == 1, "Kupo missing faucet match")
            require(matches[0]["transaction_id"] == utxos[0]["tx_hash"] and matches[0]["output_index"] == utxos[0]["output_index"], "Kupo outref mismatch")
            require(str(matches[0]["value"]["coins"]) == "900000000000", "Kupo Value mismatch")
            require(matches[0]["datum_hash"] is None, "Kupo absent datum must remain null")
            status, failure = request(1442, "/matches/*?spent&unspent")
            require(status == 400, "Kupo invalid filter accepted")
            status, patterns = request(1442, "/patterns", {"patterns": [address]}, method="PUT")
            require(status == 200 and patterns == ["*"], "Kupo pattern writes changed global index semantics")
            status, _ = request(1442, f"/patterns/{address}", method="DELETE")
            require(status == 400, "Kupo global pattern deletion unexpectedly succeeded")
        finally:
            stop(process)
        return {
            "schemaVersion": 1, "networkMagic": 42,
            "checkedAt": datetime.now(timezone.utc).isoformat(),
            "release": pin["release"], "commit": pin["commit"], "binarySHA256": pin["binarySHA256"],
            "tip": tip, "blocks": blocks, "utxos": outputs,
            "rejections": outcomes,
            "checks": ["actual process startup", "forged private-network block", "faucet Value and null datum", "v1alpha/v1beta FetchBlock and ReadUtxos", "malformed evaluation/submission rejected", "graceful shutdown", "persistent restart and original-byte equality", "Kupo exact outref/Value and invalid-filter rejection", "Kupo global-index patterns and deletion refusal"],
            "gaps": ["no signed wallet transaction or positive submission", "no production provider parity or soak", "ledger rollback is a separate pinned source test; devnet restart is not rollback"]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, required=True)
    parser.add_argument("--receipt", type=Path, help="new output file for Go receipt verification")
    args = parser.parse_args()
    receipt = qualify(args.binary.resolve())
    if args.receipt:
        with args.receipt.open("x") as target:
            json.dump(receipt, target, indent=2)
            target.write("\n")
    print(json.dumps({key: receipt[key] for key in ("release", "commit", "checks", "gaps")}, indent=2))


if __name__ == "__main__":
    main()

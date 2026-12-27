import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync, existsSync, mkdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { isDeepStrictEqual } from "node:util";
import { Data, KeyHash, PlutusV3, ScriptHash } from "@evolution-sdk/evolution";
import { SERVICE_ADDRESS } from "@aggro/types";
import type { ContractRelease } from "@aggro/api";
import { paymentKeyHash, scriptAddressFromHash, verifyContractRelease, serviceAddressForNetwork } from "./scripts.ts";
import { outputReference } from "./plutus-data.ts";
import type { NetworkId } from "./network.ts";

/** Offline compiler application. No seed is invented, reserved, signed or spent. */
export function compileRelease(network: NetworkId, seed: string, id: string, feeAuthorizationKeyHash?: string, legacy = false): ContractRelease {
  if (!legacy && (!/^[a-f0-9]{56}$/.test(feeAuthorizationKeyHash ?? "") || feeAuthorizationKeyHash === KeyHash.toHex(paymentKeyHash(SERVICE_ADDRESS)))) throw new Error("Supply a dedicated --fee-authorization-key-hash from the operator KMS Ed25519 public key.");
  const match = /^([a-f0-9]{64})#([0-9]+)$/.exec(seed);
  if (!match || Number(match[2]) > 65535 || !/^[a-zA-Z0-9._-]{1,80}$/.test(id)) throw new Error("Supply an explicit release ID and valid operator-controlled seed outref.");
  const work = mkdtempSync(join(tmpdir(), "aggro-release-"));
  const blueprint = resolve(dirname(fileURLToPath(import.meta.url)), legacy ? "../../contracts/archive/legacy-v1-plutus.json" : "../../contracts/plutus.json");
  const scripts: ContractRelease["scripts"] = {} as ContractRelease["scripts"];
  const service = KeyHash.toBytes(paymentKeyHash(SERVICE_ADDRESS));
  const parameters = legacy ? [service] : [service, KeyHash.toBytes(KeyHash.fromHex(feeAuthorizationKeyHash!))];
  function apply(name: "registry" | "ask" | "bid", params: Data.Data[]) {
    let input = blueprint;
    for (const [index, param] of params.entries()) {
      const output = join(work, `${name}-${index}.json`);
      execFileSync("aiken", ["blueprint", "apply", "--in", input, "--out", output, "--module", name, "--validator", name, Data.toCBORHex(param)], { stdio: "pipe" });
      input = output;
    }
    const result = JSON.parse(readFileSync(input, "utf8")) as { validators: Array<{ title: string; compiledCode: string; hash: string; parameters?: unknown[] }> };
    const row = result.validators.find(row => row.title === `${name}.${name}.spend`);
    if (!row || row.parameters?.length || !/^(?:[a-f0-9]{2})+$/.test(row.compiledCode)) throw new Error(`Aiken did not fully apply ${name}`);
    const script = new PlutusV3.PlutusV3({ bytes: new Uint8Array(Buffer.from(row.compiledCode, "hex")) });
    const hash = ScriptHash.fromScript(script);
    if (ScriptHash.toHex(hash) !== row.hash) throw new Error(`Aiken ${name} script hash mismatch`);
    scripts[name] = { cbor: row.compiledCode, hash: row.hash, address: scriptAddressFromHash(hash, network), language: "PlutusV3" };
    return new Uint8Array(Buffer.from(row.hash, "hex"));
  }
  try {
    const registry = apply("registry", [...parameters, outputReference({ txHash: match[1]!, index: Number(match[2]) })]);
    const ask = apply("ask", [...parameters, registry]);
    apply("bid", [...parameters, ask, registry]);
    const release = { id, network, seed, blueprintSha256: createHash("sha256").update(readFileSync(blueprint)).digest("hex"), serviceAddress: serviceAddressForNetwork(network, !legacy), ...(legacy ? {} : { feeAuthorizationKeyHash: feeAuthorizationKeyHash!, serviceFeeVersion: "holder-v1" as const }), scripts };
    verifyContractRelease(release, network);
    return release;
  } finally { rmSync(work, { recursive: true, force: true }); }
}

/** Hash/address consistency is insufficient: derive the complete reviewed
 * release again using Aiken, including its blueprint, seed and service key. */
export function verifyDerivedRelease(release: ContractRelease): void {
  if (!release || !["mainnet","preprod","preview"].includes(release.network)) throw new Error("Invalid contract release network.");
  const derived = compileRelease(release.network as NetworkId,release.seed,release.id,release.feeAuthorizationKeyHash,release.serviceFeeVersion === undefined);
  if (!isDeepStrictEqual(derived,release)) throw new Error("Contract release differs from the Aiken-derived reviewed blueprint and parameters.");
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2);
  const options = Object.fromEntries(args.map((value, index) => value.startsWith("--") ? [value.slice(2), args[index + 1]] : []).filter(pair => pair.length));
  if (options["verify-file"]) {
    verifyDerivedRelease(JSON.parse(readFileSync(resolve(options["verify-file"]),"utf8")));
    console.info("Contract release rederived with Aiken.");
  } else {
  const network = options.network as NetworkId;
  if (!["mainnet", "preprod", "preview"].includes(network) || !options.seed || !options.id || !options.output) throw new Error("Usage: --network mainnet --seed HASH#INDEX --id v1 --fee-authorization-key-hash KEYHASH --output packages/contracts/releases/mainnet-v2.json");
  const release = compileRelease(network, options.seed, options.id, options["fee-authorization-key-hash"]);
  // The contracts:release script runs from packages/tx; documented outputs are repo-relative.
  const output = resolve(dirname(fileURLToPath(import.meta.url)), "../../..", options.output);
  if (existsSync(output)) {
    const previous = JSON.parse(readFileSync(output, "utf8"));
    if (previous !== null && JSON.stringify(previous) !== JSON.stringify(release)) throw new Error("An immutable release already exists at this path; choose a new versioned path.");
  }
  mkdirSync(dirname(output), { recursive: true });
  writeFileSync(output, JSON.stringify(release, null, 2) + "\n");
  console.info(`Verified Aiken release ${release.id}; review and version ${output}, pin it in packages/contracts/releases/${network}.json, and run bun run api:generate. Rebuild the backend image and Vercel storefront from those pins, then configure Render CONTRACT_RELEASE_FILE to the mounted reviewed manifest; see packages/contracts/README.md.`);
  }
}

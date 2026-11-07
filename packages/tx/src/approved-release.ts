import type { ContractRelease } from "@aggro/api";
import mainnet from "../../contracts/releases/mainnet.json";
import preprod from "../../contracts/releases/preprod.json";
import preview from "../../contracts/releases/preview.json";
import history from "../../../backend/registry/fee-authorization-history.json";

const networks = ["mainnet", "preprod", "preview"] as const;

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function exactKeys(value: Record<string, unknown>, keys: readonly string[]): boolean {
  return Object.keys(value).length === keys.length && keys.every(key => Object.hasOwn(value, key));
}

function hex(value: unknown, length?: number): value is string {
  return typeof value === "string" && /^(?:[a-f0-9]{2})+$/.test(value) && (length === undefined || value.length === length);
}

function releaseScript(value: unknown): value is ContractRelease["scripts"]["ask"] {
  return record(value) && exactKeys(value, ["cbor", "hash", "address", "language"]) &&
    hex(value.cbor) && hex(value.hash, 56) && typeof value.address === "string" && value.address.length > 0 && value.language === "PlutusV3";
}

function releaseShape(value: unknown, network: ContractRelease["network"]): value is ContractRelease {
  if (!record(value)) return false;
  const holder = Object.hasOwn(value, "serviceFeeVersion") || Object.hasOwn(value, "feeAuthorizationKeyHash");
  const keys = ["id", "network", "seed", "blueprintSha256", "serviceAddress", "scripts"];
  if (holder) keys.push("serviceFeeVersion", "feeAuthorizationKeyHash");
  if (!exactKeys(value, keys) || !networks.some(known => known === value.network) || value.network !== network ||
      typeof value.id !== "string" || !/^[a-zA-Z0-9._-]{1,80}$/.test(value.id) ||
      typeof value.seed !== "string" || !/^[a-f0-9]{64}#[0-9]{1,5}$/.test(value.seed) || Number(value.seed.split("#")[1]) > 65535 ||
      !hex(value.blueprintSha256, 64) || typeof value.serviceAddress !== "string" || !value.serviceAddress ||
      !record(value.scripts) || !exactKeys(value.scripts, ["ask", "bid", "registry"])) return false;
  return (!holder || value.serviceFeeVersion === "holder-v1" && hex(value.feeAuthorizationKeyHash, 56)) &&
    releaseScript(value.scripts.ask) && releaseScript(value.scripts.bid) && releaseScript(value.scripts.registry);
}

/** Narrow imported JSON without casting widened strings into release literals.
 * Script cryptographic identity is still verified by the normal script reader. */
export function readApprovedRelease(value: unknown, network: ContractRelease["network"]): ContractRelease | null {
  if (value === null) return null;
  if (!releaseShape(value, network)) throw new Error("Invalid compiled contract release.");
  return value;
}

// A null pin is unavailable; a real pin does not change separate activation gates.
export const approvedReleases: Record<string, ContractRelease | null> = {
  mainnet: readApprovedRelease(mainnet, "mainnet"),
  preprod: readApprovedRelease(preprod, "preprod"),
  preview: readApprovedRelease(preview, "preview"),
};

type ApprovedFeeRelease = Pick<ContractRelease, "network" | "feeAuthorizationKeyHash">;

function reviewedHistory(): ReadonlyMap<string, readonly string[]> {
  if (history.version !== 1 || Object.keys(history).length !== 2 || Object.keys(history.networks).length !== networks.length) {
    throw new Error("Invalid compiled fee authorization history.");
  }
  const result = new Map<string, readonly string[]>();
  for (const network of networks) {
    const keys: unknown = history.networks[network];
    if (!Array.isArray(keys) || keys.some(key => typeof key !== "string" || !/^[a-f0-9]{56}$/.test(key)) || new Set(keys).size !== keys.length) {
      throw new Error("Invalid compiled fee authorization key history.");
    }
    result.set(network, Object.freeze([...keys]));
  }
  return result;
}

const feeHistory = reviewedHistory();

/** Reviewed historical keys plus the current matching approved release. */
export function approvedFeeAuthorizationKeys(
  network: string,
  release: ApprovedFeeRelease | null = approvedReleases[network] ?? null,
): readonly string[] {
  const archived = feeHistory.get(network);
  if (!archived) return [];
  const current = release?.network === network ? release.feeAuthorizationKeyHash : undefined;
  if (current === undefined) return [...archived];
  if (!/^[a-f0-9]{56}$/.test(current)) throw new Error("Invalid approved fee authorization key.");
  return [...new Set([...archived, current])];
}

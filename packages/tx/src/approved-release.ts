import type { ContractRelease } from "@aggro/api";
import mainnet from "../../contracts/releases/mainnet.json";
import preprod from "../../contracts/releases/preprod.json";
import preview from "../../contracts/releases/preview.json";
import history from "../../../backend/registry/fee-authorization-history.json";

// null deliberately disables trading until the operator freezes a real release.
export const approvedReleases: Record<string, ContractRelease | null> = { mainnet, preprod, preview };

type ApprovedFeeRelease = Pick<ContractRelease, "network" | "feeAuthorizationKeyHash">;
const networks = ["mainnet", "preprod", "preview"] as const;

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

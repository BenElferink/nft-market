import { parseBalance, type ParsedBalance } from "@ada-anvil/weld";
import { assetKindFromQuantity } from "@aggro/types";
import { isAggroFeeReceiptPolicy, isAggroFeeReceiptUnit } from "@/lib/fee-receipts";

/** Stable empty set so session snapshots do not change when a wallet holds no NFTs. */
export const EMPTY_HELD_UNITS: ReadonlySet<string> = new Set();

/**
 * Selectable NFT units (quantity 1) in a CIP-30 `getBalance` value.
 * Protocol receipts stay in the original balance for funding and change.
 * Listed NFTs are locked on a script, so they are absent here.
 */
export function nftUnitsFromBalance(balance: unknown): ReadonlySet<string> {
  if (balance == null || balance === "") return EMPTY_HELD_UNITS;
  let parsed: ParsedBalance;
  try {
    parsed = parseBalance(balance);
  } catch {
    return EMPTY_HELD_UNITS;
  }
  const units = new Set<string>();
  for (const [policy, assets] of Object.entries(parsed)) {
    if (policy === "cardano" || !/^[0-9a-f]{56}$/.test(policy) || isAggroFeeReceiptPolicy(policy)) continue;
    for (const [name, qty] of Object.entries(assets)) {
      if (!/^[0-9a-f]{0,64}$/.test(name)) continue;
      if (assetKindFromQuantity(qty) !== "nft") continue;
      units.add(`${policy}${name}`);
    }
  }
  return units.size === 0 ? EMPTY_HELD_UNITS : units;
}

export function sessionHoldsUnit(units: ReadonlySet<string> | undefined, unit?: string | null): boolean {
  if (!units || !unit || isAggroFeeReceiptUnit(unit)) return false;
  return units.has(unit.toLowerCase());
}

export function sessionHoldsPolicy(units: ReadonlySet<string> | undefined, policyId?: string | null): boolean {
  if (!units || !policyId || isAggroFeeReceiptPolicy(policyId)) return false;
  const policy = policyId.toLowerCase();
  for (const unit of units) {
    if (unit.startsWith(policy)) return true;
  }
  return false;
}

import { legacyFeePolicy, readAppNetwork } from "@aggro/tx";
import { approvedFeeAuthorizationKeys } from "@aggro/tx/approved-release";

const policyCache = new Map<string, ReadonlySet<string>>();

/** Only reviewed release keys identify protocol receipts; token metadata cannot. */
function receiptPolicies(): ReadonlySet<string> {
  const keys = approvedFeeAuthorizationKeys(readAppNetwork());
  const identity = keys.join(":");
  let policies = policyCache.get(identity);
  if (!policies) {
    policies = new Set(keys.map(legacyFeePolicy));
    policyCache.set(identity, policies);
  }
  return policies;
}

export function isAggroFeeReceiptPolicy(policy: string): boolean {
  return /^[a-f0-9]{56}$/i.test(policy) && receiptPolicies().has(policy.toLowerCase());
}

export function isAggroFeeReceiptUnit(unit?: string | null): boolean {
  return Boolean(unit && /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/i.test(unit) && isAggroFeeReceiptPolicy(unit.slice(0, 56)));
}

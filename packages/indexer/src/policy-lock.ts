type NativeScript = {
  type?: string;
  slot?: number;
  required?: number;
  scripts?: NativeScript[];
};

/** True when a native/timelock script can still mint at `slot`. Unknown scripts return null. */
export function nativeScriptCanMint(script: NativeScript, slot: number): boolean | null {
  switch (script.type) {
    case "sig":
      return true;
    case "before":
      return typeof script.slot === "number" ? slot < script.slot : null;
    case "after":
      return typeof script.slot === "number" ? slot >= script.slot : null;
    case "all":
    case "any":
    case "atLeast": {
      const parts = (script.scripts ?? []).map((child) => nativeScriptCanMint(child, slot));
      if (!parts.length || parts.some((part) => part == null)) return null;
      if (script.type === "all") return parts.every(Boolean);
      if (script.type === "any") return parts.some(Boolean);
      return parts.filter(Boolean).length >= (script.required ?? 0);
    }
    default:
      return null;
  }
}

/** True when the policy can no longer mint. Null when the script is missing or Plutus. */
export function policyLockedFromScript(script: unknown, tipSlot: number): boolean | null {
  if (!script || typeof script !== "object") return null;
  const canMint = nativeScriptCanMint(script as NativeScript, tipSlot);
  if (canMint == null) return null;
  return !canMint;
}

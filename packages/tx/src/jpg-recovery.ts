import { Data } from "@evolution-sdk/evolution";

const fields = (raw: Data.Data | undefined, index: bigint, count: number) => raw instanceof Data.Constr && raw.index === index && raw.fields.length === count ? raw.fields : null;
const credential = (raw: Data.Data | undefined) => raw instanceof Data.Constr && (raw.index === 0n || raw.index === 1n) && raw.fields.length === 1 && raw.fields[0] instanceof Uint8Array && raw.fields[0].length === 28;
function address(raw: Data.Data | undefined): boolean {
  const f = fields(raw,0n,2);
  if (!f || !credential(f[0])) return false;
  if (fields(f[1],1n,0)) return true;
  const some = fields(f[1],0n,1);
  if (!some) return false;
  const hash = fields(some[0],0n,1);
  if (hash) return credential(hash[0]);
  const pointer = fields(some[0],1n,3);
  return !!pointer && pointer.every(n => typeof n === "bigint" && n >= 0n && n <= 0xffffffffffffffffn);
}

/** The cancel branches eagerly decode payout types even though they do not
 * enforce sale economics. Keep typed zero/negative terms recoverable without
 * interpreting them as a price or a requested payment. */
export function typedJpgRecoveryPayouts(raw: Data.Data | undefined, profile: "jpg-v2-swap" | "jpg-v3-ask"): boolean {
  if (!Array.isArray(raw) || raw.length > 32) return false;
  return raw.every(item => {
    const f = fields(item,0n,2);
    if (!f || !address(f[0])) return false;
    if (profile === "jpg-v3-ask") return typeof f[1] === "bigint";
    if (!(f[1] instanceof Map) || f[1].size > 64) return false;
    for (const [policy,tuple] of f[1]) {
      const value = fields(tuple,0n,2);
      if (!(policy instanceof Uint8Array) || policy.length !== 0 && policy.length !== 28 || !value || typeof value[0] !== "bigint" || !(value[1] instanceof Map) || value[1].size > 64) return false;
      for (const [name,quantity] of value[1]) if (!(name instanceof Uint8Array) || name.length > 32 || typeof quantity !== "bigint") return false;
    }
    return true;
  });
}

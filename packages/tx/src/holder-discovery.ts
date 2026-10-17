import { Address, Assets, CBOR, TransactionHash, TransactionInput, TxOut } from "@evolution-sdk/evolution";

export type HolderHint = { outRef: { txHash: string; index: number }; unit: string; address: string };

/** Wallet data is an untrusted hint only; the backend independently resolves every outref. */
export function discoverHolderHints(cbors: readonly string[], policies: readonly string[]): HolderHint[] {
  if (cbors.length > 5000 || policies.length > 2 || policies.some(policy => !/^[a-f0-9]{56}$/.test(policy))) throw new Error("Holder discovery exceeds safe limits.");
  let bytes = 0;
  const hints: HolderHint[] = [], seen = new Set<string>(), counts = new Map<string, number>();
  for (const hex of cbors) {
    if (typeof hex !== "string" || hex.length > 65536 || hex.length % 2 || !/^[a-fA-F0-9]*$/.test(hex)) throw new Error("Malformed wallet UTxO.");
    bytes += hex.length / 2;
    if (bytes > 4_000_000) throw new Error("Wallet UTxO response exceeds safe limits.");
    const pair = CBOR.fromCBORHex(hex);
    if (!Array.isArray(pair) || pair.length !== 2) throw new Error("Malformed wallet UTxO pair.");
    const input = TransactionInput.fromCBORBytes(CBOR.toCBORBytes(pair[0]));
    const output = TxOut.fromCBORBytes(CBOR.toCBORBytes(pair[1]));
    if (output.address.paymentCredential._tag !== "KeyHash" || output.datumOption || output.scriptRef) continue;
    for (const unit of Assets.getUnits(output.assets)) {
      const policy = unit.slice(0, 56);
      if (!policies.includes(policy) || Assets.getByUnit(output.assets, unit) !== 1n || (counts.get(policy) ?? 0) >= 2 || /^(000643b0|0014df10|001bc280)/.test(unit.slice(56))) continue;
      const outRef = { txHash: TransactionHash.toHex(input.transactionId), index: Number(input.index) };
      const key = `${outRef.txHash}#${outRef.index}/${unit}`;
      if (seen.has(key)) continue;
      seen.add(key); counts.set(policy, (counts.get(policy) ?? 0) + 1);
      hints.push({ outRef, unit, address: Address.toBech32(output.address) });
    }
  }
  return hints;
}

import type { UtxoRef } from "@aggro/types";

/** A review selects the exact source output, even if its display ID is reused. */
export function orderSourceKey(order: { utxo: UtxoRef }): string {
  return `${order.utxo.txHash}#${order.utxo.index}`;
}

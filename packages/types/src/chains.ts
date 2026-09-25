/**
 * Aggro desks **UTXO-model chains only**. Account-model networks are out of
 * product scope.
 *
 * Live today: Cardano. Reserved (badges / `?chain=` / ports, not trading):
 * Bitcoin, Dogecoin.
 *
 * A CIP-30 Cardano wallet cannot sign those other chains. Cardano payment
 * keys are Ed25519; Bitcoin/Dogecoin spend secp256k1, with different
 * address encodings and tx serializers. Cross-chain needs a `UtxoChainPort`
 * plus a **chain-native** wallet connector - see `chain-port.ts`.
 */
export type ChainId = "cardano" | "bitcoin" | "dogecoin";

export const DEFAULT_CHAIN: ChainId = "cardano";

export const CHAIN_LABEL: Record<ChainId, string> = {
  cardano: "Cardano",
  bitcoin: "Bitcoin",
  dogecoin: "Dogecoin",
};

export const CHAIN_ORDER: ChainId[] = ["cardano", "bitcoin", "dogecoin"];

/** CSS tone name for each desk - Cardano blue, Bitcoin gold, Dogecoin beige. */
export const CHAIN_TONE: Record<ChainId, "cardano" | "bitcoin" | "dogecoin"> = {
  cardano: "cardano",
  bitcoin: "bitcoin",
  dogecoin: "dogecoin",
};

/** Native currency symbol shown on every amount. */
export const CHAIN_CURRENCY_SYMBOL: Record<ChainId, string> = {
  cardano: "₳",
  bitcoin: "₿",
  dogecoin: "Ð",
};

export function chainCurrencySymbol(chain: ChainId | undefined): string {
  return CHAIN_CURRENCY_SYMBOL[resolveChain(chain)];
}

/** Chains Aggro actually desks today. Others stay labeled but not live. */
export const LIVE_CHAINS: readonly ChainId[] = ["cardano"];

export function isChainLive(chain: ChainId | undefined): boolean {
  return LIVE_CHAINS.includes(resolveChain(chain));
}

export function chainLabel(chain: ChainId | undefined): string {
  return CHAIN_LABEL[chain ?? DEFAULT_CHAIN];
}

export function resolveChain(chain: ChainId | undefined): ChainId {
  return chain ?? DEFAULT_CHAIN;
}

/** A wallet address belongs to one UTXO desk. Unknown encodings stay Cardano. */
export function chainFromAddress(address: string | null | undefined): ChainId {
  if (!address) return DEFAULT_CHAIN;
  const value = address.trim();
  if (/^(addr1|addr_test1|stake1|stake_test1|DdzFF)/i.test(value))
    return "cardano";
  if (/^(bc1|tb1|bcrt1)/i.test(value)) return "bitcoin";
  if (/^D(?!dzFF)/i.test(value)) return "dogecoin";
  return DEFAULT_CHAIN;
}

/** `undefined` selected means every chain (the All view). */
export function matchesChain(
  itemChain: ChainId | undefined,
  selected?: ChainId,
): boolean {
  if (!selected) return true;
  return resolveChain(itemChain) === selected;
}

const CHAIN_SET = new Set<string>(CHAIN_ORDER);

/** Parse a chain id from a path segment or `?chain=`. Unknown values are ignored. */
export function parseChainParam(
  value: string | string[] | undefined | null,
): ChainId | undefined {
  const raw = Array.isArray(value) ? value[0] : value;
  if (!raw) return undefined;
  const key = raw.trim().toLowerCase();
  return CHAIN_SET.has(key) ? (key as ChainId) : undefined;
}

export function parseLiveChainParam(
  value: string | string[] | undefined | null,
): ChainId | undefined {
  const chain = parseChainParam(value);
  return chain && LIVE_CHAINS.includes(chain) ? chain : undefined;
}

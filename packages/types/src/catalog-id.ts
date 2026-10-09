import { DEFAULT_CHAIN, parseChainParam, resolveChain, type ChainId } from "./chains.ts";

/** Cardano policy id is 28 bytes hex. Other desks use `catalogLocalId` as the collection key. */
export const CARDANO_POLICY_LEN = 56;
export const CARDANO_POLICY_ID = /^[0-9a-f]{56}$/;

/** Catalog identity. Accepts `chain:localId` or a bare local id. */
export function catalogLocalId(value: string): string {
  return parseCatalogDocId(value).localId;
}

export function parseCatalogDocId(docId: string): { chain: ChainId; localId: string } {
  const raw = docId.trim().toLowerCase();
  const idx = raw.indexOf(":");
  if (idx > 0) {
    const chain = parseChainParam(raw.slice(0, idx));
    if (chain) return { chain, localId: raw.slice(idx + 1) };
  }
  return { chain: DEFAULT_CHAIN, localId: raw };
}

export function catalogDocId(chain: ChainId | undefined, localId: string): string {
  return `${resolveChain(chain)}:${catalogLocalId(localId)}`;
}

/**
 * Point-read candidates. Namespaced id first; Cardano also tries the legacy
 * unprefixed policy/unit/listing id so in-flight catalogs keep resolving.
 */
export function catalogDocIdCandidates(chain: ChainId | undefined, localId: string): string[] {
  const desk = resolveChain(chain);
  const local = catalogLocalId(localId);
  const prefixed = `${desk}:${local}`;
  if (desk === "cardano" && local && local !== prefixed) return [prefixed, local];
  return [prefixed];
}

export type IndexStateKind = "run" | "chain-run" | "market-run" | "cursor" | "home";

export function indexStateDocId(
  kind: IndexStateKind,
  chain: ChainId | undefined,
): string {
  return `${resolveChain(chain)}-${kind}`;
}

export function indexStateDocIdCandidates(
  kind: IndexStateKind,
  chain: ChainId | undefined,
): string[] {
  const desk = resolveChain(chain);
  const namespaced = indexStateDocId(kind, desk);
  if (desk === "cardano") return [namespaced, kind];
  return [namespaced];
}

export function splitCardanoUnit(unit: string): { policyId: string; assetName: string } {
  const raw = catalogLocalId(unit);
  return {
    policyId: raw.slice(0, CARDANO_POLICY_LEN),
    assetName: raw.slice(CARDANO_POLICY_LEN),
  };
}

export function isCardanoPolicyId(value: string): boolean {
  return CARDANO_POLICY_ID.test(catalogLocalId(value));
}

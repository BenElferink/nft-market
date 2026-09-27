import { chainFromAddress, parseChainParam, resolveChain, type ChainId } from "./chains.ts";

export function collectionPath(policyId: string, chain?: ChainId): string {
  return `/collections/${resolveChain(chain)}/${policyId}`;
}

export function collectionSettingsPath(policyId: string, chain?: ChainId): string {
  return `${collectionPath(policyId, chain)}/settings`;
}

export function collectionApiPath(policyId: string, chain?: ChainId): string {
  return `/api/collections/${resolveChain(chain)}/${policyId}`;
}

export function collectionMintImageApiPath(policyId: string, chain?: ChainId): string {
  return `${collectionApiPath(policyId, chain)}/mint-image`;
}

export function assetPath(
  unit: string,
  chain?: ChainId,
  query?: { migrate?: string | boolean },
): string {
  const path = `/asset/${resolveChain(chain)}/${unit}`;
  const migrate = query?.migrate;
  if (migrate === true || migrate === "1") return `${path}?migrate=1`;
  if (typeof migrate === "string" && migrate) return `${path}?migrate=${encodeURIComponent(migrate)}`;
  return path;
}

export function walletPath(address: string, chain?: ChainId): string {
  const desk = resolveChain(chain ?? chainFromAddress(address));
  if (!address) return `/wallet/${desk}`;
  return `/wallet/${desk}/${encodeURIComponent(address)}`;
}

export function walletHoldingsApiPath(address: string, chain?: ChainId): string {
  const desk = resolveChain(chain ?? chainFromAddress(address));
  return `/api/wallet/${desk}/holdings?address=${encodeURIComponent(address)}`;
}

/** Path segment → ChainId. Unknown values are not a desk. */
export function chainFromSegment(value: string | undefined): ChainId | undefined {
  return parseChainParam(value);
}

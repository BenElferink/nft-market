/** CIP-67 4-byte asset-name prefixes (hex). CIP-68 NFTs use 100 + 222 as a pair. */
export const CIP67_LABEL = {
  referenceNft: "000643b0",
  userNft: "000de140",
  ft: "0014df10",
  richFt: "001bc280",
} as const;

export type MetadataStandard = "cip-25" | "cip-68";

export function cip67Label(assetNameHex: string): 100 | 222 | 333 | 444 | null {
  const hex = assetNameHex.trim().toLowerCase();
  if (hex.startsWith(CIP67_LABEL.referenceNft)) return 100;
  if (hex.startsWith(CIP67_LABEL.userNft)) return 222;
  if (hex.startsWith(CIP67_LABEL.ft)) return 333;
  if (hex.startsWith(CIP67_LABEL.richFt)) return 444;
  return null;
}

/** Identity key for one NFT. CIP-68 user + reference tokens share the suffix after the label. */
export function nftIdentityKey(policyId: string, assetNameHex: string): string {
  const label = cip67Label(assetNameHex);
  if (label == null) return `${policyId}${assetNameHex.toLowerCase()}`;
  return `${policyId}${assetNameHex.slice(8).toLowerCase()}`;
}

export function isCip68AssetName(assetNameHex: string): boolean {
  const label = cip67Label(assetNameHex);
  return label === 100 || label === 222;
}

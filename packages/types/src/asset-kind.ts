/** Cardano native-asset classification from on-chain quantity. */
export type AssetKind = "nft" | "token" | "burned";

export function parseAssetQuantity(quantity?: string | number | bigint | null): bigint {
  if (quantity === undefined || quantity === null || quantity === "") return 0n;
  try {
    const n = BigInt(quantity);
    return n < 0n ? 0n : n;
  } catch {
    return 0n;
  }
}

/** Quantity 1 is an NFT, greater than 1 is a token; zero or unknown supply is unavailable. */
export function assetKindFromQuantity(quantity?: string | number | bigint | null): AssetKind {
  const q = parseAssetQuantity(quantity);
  if (q === 0n) return "burned";
  if (q === 1n) return "nft";
  return "token";
}

export function assetKindLabel(kind: AssetKind): string {
  if (kind === "nft") return "NFT";
  if (kind === "token") return "Token";
  return "Burned";
}

export function assetKindActionReason(
  kind: AssetKind,
  action: "buy" | "offer" | "list" | "migrate" | "updatePrice",
): string | null {
  if (kind === "burned") return "This asset is burned";
  if (kind === "token" && action === "offer") return "Offers are NFT-only (quantity 1)";
  return null;
}

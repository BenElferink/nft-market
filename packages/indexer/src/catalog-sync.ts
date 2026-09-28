import {
  cip67Label,
  displayAssetName,
  nftIdentityKey,
  resolveChain,
  splitCardanoUnit,
  type CollectionRecord,
  type Listing,
  type MetadataStandard,
} from "@aggro/types";
import { metadataRecordFromDatumCbor } from "@aggro/tx/plutus-data";
import { applyCachedMetadata, listingFromUtxo, type BfTxUtxos, type BlockfrostConfig } from "./blockfrost.ts";
import type { AssetMetaDoc } from "./firebase.ts";
import { metadataFromOnchain, needsAssetMetadata, type AssetMetadata } from "./metadata.ts";
import {
  amountFromKupoValue,
  matchToBfUtxo,
  resolveMatchDatum,
  unitFromKupoAssetKey,
  type KupoConfig,
  type KupoMatch,
} from "./kupo.ts";

export function extraPolicyIds(): string[] {
  return (process.env.MARKET_POLICIES ?? "")
    .split(",")
    .map((row) => row.trim().toLowerCase())
    .filter((row) => /^[0-9a-f]{56}$/.test(row));
}

export function policiesFromMatches(matches: KupoMatch[]): string[] {
  const policies = new Set<string>();
  for (const match of matches) {
    for (const key of Object.keys(match.value.assets ?? {})) {
      const unit = unitFromKupoAssetKey(key).toLowerCase();
      if (unit.length >= 56) policies.add(unit.slice(0, 56));
    }
  }
  return [...policies];
}

/** The policy walk is finished only once a window reaches the chain tip. An empty page is not completion. */
export function catalogCaughtUp(createdBefore: number, tip: number): boolean {
  return tip > 0 && createdBefore >= tip;
}

export function assetsFullyHandled(input: {
  onChainAssetCount?: number;
  stored: number;
  storedComplete: number;
}): boolean {
  const onChain = input.onChainAssetCount ?? 0;
  return onChain > 0 && input.stored === onChain && input.storedComplete === input.stored;
}

export function policyNeedsCatalog(collection: CollectionRecord | null): boolean {
  if (!collection) return true;
  if (!collection.assetsComplete) return true;
  if (collection.policyLocked) return false;
  return true;
}

export function metadataFromKupoDatum(cbor: string | null | undefined): AssetMetadata {
  if (!cbor) return {};
  const record = metadataRecordFromDatumCbor(cbor);
  return record ? metadataFromOnchain(record) : {};
}

export async function metadataFromMatch(
  cfg: KupoConfig,
  match: KupoMatch,
  cache: Map<string, string | null>,
  bfCfg?: BlockfrostConfig | null,
): Promise<AssetMetadata> {
  const cbor = await resolveMatchDatum(cfg, match, cache, bfCfg);
  return metadataFromKupoDatum(cbor);
}

export function listingStubFromAsset(doc: AssetMetaDoc): Listing {
  const chain = resolveChain(doc.chain);
  const parts = chain === "cardano" ? splitCardanoUnit(doc.unit) : { policyId: "", assetName: "" };
  const policyId = doc.policyId ?? parts.policyId;
  const assetName = doc.assetName ?? parts.assetName;
  return {
    id: `asset:${doc.unit}`,
    venue: "aggro",
    chain,
    utxo: { txHash: "0".repeat(64), index: 0 },
    asset: { policyId, assetName, unit: doc.unit },
    name: doc.name || displayAssetName(assetName, policyId.slice(0, 8)),
    image: doc.image || "",
    files: doc.files,
    priceLovelace: "0",
    seller: "",
    collectionPolicyId: policyId,
    description: doc.description,
    traits: doc.traits,
  };
}

export function mergeDeskListings(listed: Listing[], assets: AssetMetaDoc[]): Listing[] {
  const seen = new Set(listed.map((row) => row.asset.unit.toLowerCase()));
  const extra = assets
    .filter((row) => {
      const unit = row.unit.toLowerCase();
      if (seen.has(unit)) return false;
      const name = row.assetName ?? (resolveChain(row.chain) === "cardano" ? splitCardanoUnit(row.unit).assetName : row.unit);
      return cip67Label(name) !== 100;
    })
    .map(listingStubFromAsset);
  return [...listed, ...extra];
}

export function collectionStandardFromUnits(units: string[]): MetadataStandard | undefined {
  if (units.some((unit) => cip67Label(unit.slice(56)) != null)) return "cip-68";
  if (units.length) return "cip-25";
  return undefined;
}

export function identityCount(units: string[]): number {
  const keys = new Set(units.map((unit) => nftIdentityKey(unit.slice(0, 56), unit.slice(56))));
  return keys.size;
}

export function decodeListingMatch(match: KupoMatch, address: string, datum?: string | null) {
  return listingFromUtxo(matchToBfUtxo(match, datum), address);
}

export function applyAssetCache(listing: Listing, cached?: AssetMetaDoc): Listing {
  return applyCachedMetadata(listing, listing, cached);
}

export function txUtxosFromMatches(matches: KupoMatch[], spent: KupoMatch): BfTxUtxos {
  return {
    hash: spent.spent_at?.transaction_id,
    inputs: [
      {
        tx_hash: spent.transaction_id,
        output_index: spent.output_index,
        address: spent.address,
        amount: amountFromKupoValue(spent.value),
      },
    ],
    outputs: matches.map((match) => ({
      address: match.address,
      amount: amountFromKupoValue(match.value),
    })),
  };
}

export function assetDocComplete(meta: AssetMetadata): boolean {
  return !needsAssetMetadata(meta);
}

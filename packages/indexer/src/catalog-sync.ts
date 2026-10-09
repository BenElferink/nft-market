import {
  CIP67_LABEL,
  assetKindFromQuantity,
  cip67Label,
  displayAssetName,
  isCatalogNft,
  nftIdentityKey,
  resolveChain,
  splitCardanoUnit,
  tokenDecimalsOrDefault,
  type CollectionRecord,
  type Listing,
  type MetadataStandard,
} from "@aggro/types";
import { metadataRecordFromDatumCbor } from "@aggro/tx/plutus-data";
import { applyCachedMetadata, listingFromUtxo, type BfTxUtxos, type BlockfrostConfig } from "./blockfrost.ts";
import type { AssetMetaDoc } from "./db/types.ts";
import { metadataFromOnchain, needsAssetMetadata, type AssetMetadata } from "./metadata.ts";
import {
  amountFromKupoValue,
  matchToBfUtxo,
  resolveMatchDatum,
  unitFromKupoAssetKey,
  type KupoConfig,
  type KupoMatch,
} from "./kupo.ts";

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

/** True when every stored asset row under the policy is marked complete. */
export function policyStoredAssetsComplete(
  rows: Array<{ complete?: boolean }>,
  onChainAssetCount?: number,
): boolean {
  if (rows.length === 0) return (onChainAssetCount ?? 0) === 0;
  const completeCount = rows.filter((row) => row.complete === true).length;
  return assetsFullyHandled({
    onChainAssetCount: onChainAssetCount ?? rows.length,
    stored: rows.length,
    storedComplete: completeCount,
  });
}

/** Slots of tip lag before a finished, still-open policy is worth another Kupo call. */
export const POLICY_RECHECK_SLOTS = 200_000;

export type CollectionSyncGate = Pick<
  CollectionRecord,
  | "assetsComplete"
  | "policyLocked"
  | "catalogCursorSlot"
  | "syncStatus"
  | "catalogRetryableErrors"
  | "catalogGapParked"
>;

/**
 * Chain-indexer policy seek: incomplete policies always sync; locked complete
 * policies never sync; open complete policies recheck after tip lag.
 * `assetsComplete: true` is ignored while retryable asset failures remain.
 */
export function needsChainPolicySync(row: CollectionSyncGate, tip = 0): boolean {
  if (row.catalogGapParked) return false;
  if ((row.catalogRetryableErrors ?? 0) > 0) return true;
  if (row.assetsComplete !== true) return true;
  if (row.policyLocked === true) return false;
  return tip > 0 && (row.catalogCursorSlot ?? 0) + POLICY_RECHECK_SLOTS < tip;
}

export function isManualResyncBusy(row: CollectionSyncGate): boolean {
  return row.syncStatus === "queued" || row.syncStatus === "processing";
}

/** Manual resync is allowed once the catalog has completed and no resync is in flight. */
export function canTriggerManualResync(row: CollectionSyncGate): boolean {
  return (
    row.assetsComplete === true &&
    (row.catalogRetryableErrors ?? 0) === 0 &&
    !isManualResyncBusy(row)
  );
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
    asset: {
      policyId,
      assetName,
      unit: doc.unit,
      ...(doc.quantity ? { quantity: doc.quantity } : {}),
      ...(doc.decimals != null && assetKindFromQuantity(doc.quantity) === "token"
        ? { decimals: tokenDecimalsOrDefault(doc.decimals) }
        : {}),
    },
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
      const name =
        row.assetName ??
        (resolveChain(row.chain) === "cardano" ? splitCardanoUnit(row.unit).assetName : row.unit);
      return isCatalogNft({ quantity: row.quantity, assetName: name });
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

/** Minimal Kupo output identity carried on sync-asset queue messages. */
export type SyncAssetMatchRef = {
  transactionId: string;
  outputIndex: number;
  slot?: number;
  datumHash?: string | null;
  datum?: string | null;
  datumType?: "inline" | "hash" | null;
};

export function syncAssetMatchRef(match: KupoMatch): SyncAssetMatchRef {
  return {
    transactionId: match.transaction_id,
    outputIndex: match.output_index,
    ...(match.created_at?.slot_no != null ? { slot: match.created_at.slot_no } : {}),
    ...(match.datum_hash != null ? { datumHash: match.datum_hash } : {}),
    ...(match.datum != null ? { datum: match.datum } : {}),
    ...(match.datum_type != null ? { datumType: match.datum_type } : {}),
  };
}

export function kupoMatchFromSyncRef(ref: SyncAssetMatchRef): KupoMatch {
  return {
    transaction_id: ref.transactionId,
    output_index: ref.outputIndex,
    address: "",
    value: { coins: 0 },
    ...(ref.datumHash != null ? { datum_hash: ref.datumHash } : {}),
    ...(ref.datum != null ? { datum: ref.datum } : {}),
    ...(ref.datumType != null ? { datum_type: ref.datumType } : {}),
    ...(ref.slot != null ? { created_at: { slot_no: ref.slot, header_hash: "" } } : {}),
  };
}

export function findMatchForUnit(unit: string, matches: KupoMatch[]): KupoMatch | undefined {
  const needle = unit.toLowerCase();
  return matches.find((row) =>
    Object.keys(row.value.assets ?? {}).some(
      (key) => unitFromKupoAssetKey(key).toLowerCase() === needle,
    ),
  );
}

export function findCip68ReferenceMatch(unit: string, matches: KupoMatch[]): KupoMatch | undefined {
  const name = unit.slice(56);
  const label = cip67Label(name);
  if (label !== 222 && label !== 333) return undefined;
  const refName = `${CIP67_LABEL.referenceNft}${name.slice(8)}`;
  return matches.find((row) =>
    Object.keys(row.value.assets ?? {}).some((key) =>
      unitFromKupoAssetKey(key).toLowerCase().endsWith(refName),
    ),
  );
}

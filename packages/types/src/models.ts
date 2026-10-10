import type { Venue } from "./venues.ts";
import type { ChainId } from "./chains.ts";
import type { MetadataStandard } from "./cip67.ts";

export type UtxoRef = {
  txHash: string;
  index: number;
};

export type AssetRef = {
  policyId: string;
  assetName: string;
  unit: string;
  /** On-chain native-asset quantity. Omit or `"1"` is an NFT; `>1` is a token; `"0"` is burned. */
  quantity?: string;
  /** Human display scale for tokens (`quantity > 1`). Omit on NFTs. */
  decimals?: number;
};

/** CIP-25-style on-chain trait. */
export type AssetTrait = {
  trait: string;
  value: string;
};

/** One CIP-25 files[] entry, or the primary `image`. */
export type AssetMedia = {
  src: string;
  mime?: string;
  name?: string;
};

export type Listing = {
  id: string;
  venue: Venue;
  /** Home UTXO chain. Omit to default to Cardano. */
  chain?: ChainId;
  utxo: UtxoRef;
  asset: AssetRef;
  name: string;
  image: string;
  /** Extra on-chain files. The primary `image` is prepended when it is not in this list. */
  files?: AssetMedia[];
  priceLovelace: string;
  seller: string;
  collectionPolicyId: string;
  /** ISO-8601 when this ask was posted. */
  listedAt?: string;
  description?: string;
  traits?: AssetTrait[];
};

export type Offer = {
  id: string;
  venue: Venue;
  chain?: ChainId;
  utxo: UtxoRef;
  kind: "asset" | "collection";
  policyId: string;
  assetName?: string;
  amountLovelace: string;
  offeror: string;
};

export type CollectionRecord = {
  policyId: string;
  chain?: ChainId;
  title: string;
  /** True after the owner saves a title in collection settings. Derived names never replace it. */
  titleOwnerSet?: boolean;
  /**
   * True after the owner uploads a logo or banner. Derived last-mint art never
   * replaces either file once this is set.
   */
  mediaOwnerSet?: boolean;
  description: string;
  logo: string;
  banner: string;
  socials: {
    twitter?: string;
    discord?: string;
    website?: string;
  };
  /** Cardano wallet identity used for collection ownership and wallet grouping. */
  ownerStakeKey?: string;
  /** Payment address used as the royalty payout destination. */
  ownerAddress: string;
  /** Policy royalty in bps. Omit, 0, or missing means no royalty. */
  royaltyBps?: number;
  floorLovelace?: string;
  bestBidLovelace?: string;
  /** Distinct NFTs under this policy (CIP-68 user+reference pair counts as one). */
  assetCount?: number;
  /** Catalog NFT rows under this policy (excludes tokens and CIP-68 reference rows). */
  nftCount?: number;
  /** Native assets under the policy. CIP-68 is typically 2× `assetCount`. */
  onChainAssetCount?: number;
  metadataStandard?: MetadataStandard;
  /** ISO-8601 first mint under this policy. */
  firstMintAt?: string;
  /** ISO-8601 most recent mint under this policy. */
  lastMintAt?: string;
  /** True when every known asset under the policy has an `assets/{unit}` doc. */
  assetsComplete?: boolean;
  /**
   * Bumped once per block that queues new asset syncs for this policy.
   * A finisher may mark the collection complete only while this value is unchanged.
   */
  catalogEpoch?: number;
  /** ISO-8601 when asset and market indexing last finished for this collection. */
  lastSyncedAt?: string;
  /** Manual or in-flight collection resync. */
  syncStatus?: "queued" | "processing";
  /** Kupo matches ETag so later catalog passes can 304. */
  catalogEtag?: string;
  /** Slot cursor while paging `policy.*` matches. */
  catalogCursorSlot?: number;
  /** True when the minting policy can no longer mint. */
  policyLocked?: boolean;
  /** All-time sale volume in lovelace across Aggro and third-party venues. */
  volumeLovelace?: string;
  /** Retryable asset sync failures under this policy (derived from `index_sync_failures`). */
  catalogRetryableErrors?: number;
  /** Kupo could not fetch a slot span at the park floor. Gap-fill owns that span; seek skips it. */
  catalogGapParked?: boolean;
};

export type SyncPipeline = "chain" | "market";

export type SyncEntityType =
  | "asset"
  | "policy_window"
  | "listing"
  | "sale"
  | "offer"
  | "activity_tx";

export type SyncErrorReason =
  | "kupo_request_failed"
  | "kupo_no_quantity"
  | "persist_failed"
  | "unknown_kupo_failure"
  | "policy_window_fetch_failed"
  | "policy_window_parked"
  | "decode_failed"
  | "datum_resolution_failed"
  | "activity_decode_failed";

/** Durable sync failure row in `index_sync_failures`. */
export type IndexSyncFailure = {
  id: string;
  chain: ChainId;
  pipeline: SyncPipeline;
  entityType: SyncEntityType;
  entityKey: string;
  reason: SyncErrorReason;
  retryable: boolean;
  attempts: number;
  firstFailedAt: number;
  lastFailedAt: number;
  message?: string;
  policyId?: string;
  /** Denormalized shard for gap-fill queries (`policyShard(policyId)`). */
  policyShard?: 0 | 1 | 2 | 3;
  venueAddress?: string;
  runId?: string;
  window?: { createdAfter: number; createdBefore: number };
  /** Next Blockfrost policy-asset page for a parked gap. Bounded fallback, not a second indexer. */
  resumePage?: number;
  pipelineHint?: string;
  resolvedAt?: number;
  /** Kupo output identity for market worker retries. */
  matchRef?: {
    transactionId: string;
    outputIndex: number;
    slot?: number;
    datumHash?: string | null;
    datum?: string | null;
    datumType?: "inline" | "hash" | null;
  };
  matchRefs?: IndexSyncFailure["matchRef"][];
  spendTx?: string;
};

/** Completed NFT sale. `soldAt` is ISO-8601. */
export type Sale = {
  id: string;
  venue: Venue;
  chain?: ChainId;
  asset: AssetRef;
  name: string;
  image: string;
  priceLovelace: string;
  soldAt: string;
  collectionPolicyId: string;
};

export type Socials = CollectionRecord["socials"];

/** Live contract ask. Stub desk rows use an empty seller and `priceLovelace` `"0"`. */
export function listingHasAsk(listing: { seller?: string; priceLovelace?: string }): boolean {
  if (!listing.seller) return false;
  if (listing.priceLovelace == null) return true;
  try {
    return BigInt(listing.priceLovelace) > 0n;
  } catch {
    return false;
  }
}

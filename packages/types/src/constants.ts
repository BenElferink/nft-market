/**
 * Flip to true when the marketplace is actually live.
 * Wallet buttons in the connect drawer stay disabled until then.
 */
export const MARKET_IS_LIVE = false;

/** 1 ADA in lovelace. */
export const LOVELACE_PER_ADA = 1_000_000n;

/**
 * Base service fee on a single-asset Aggro transaction before loyalty discounts.
 * Paid in one transaction-wide output, including when Ask and Bid share an NFT.
 */
export const TX_SERVICE_FEE = 5_000_000n;

/** Universal contract minimum, independent of loyalty tier and script-input count. */
export const MIN_TX_SERVICE_FEE = 2_000_000n;

/** ADA carried by each delivered asset output, owned by its recipient. */
export const NFT_OUTPUT_LOVELACE = 2_000_000n;

/** Base fee for a transaction containing 2–10 assets, before loyalty discounts. */
export const BULK_TX_SERVICE_FEE = 25_000_000n;

/** Compile-time payout and default registry owner. Not an env var - must match the Aiken `service` parameter. */
export const SERVICE_ADDRESS =
  "addr1q9knw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fslm56p9";
export const SERVICE_STAKE_KEY =
  "stake1u80fcwkvn0cdy2zn8hlw7vf4v4sq4q23khj4z39wtvflr5cmyn8n7";

/** Required owner X username on collection CMS (no @, no URL). */
export const DEFAULT_COLLECTION_TWITTER = "aggro_pro";

export const THEME_STORAGE_KEY = "aggro_theme";

/** Max assets in one signed transaction (cart, bulk list/unlist/buy). */
export const BULK_TX_ASSET_CAP = 10;

/** Collection logo uploads. */
export const MAX_LOGO_BYTES = 1_500_000;
/** Collection banner uploads. */
export const MAX_BANNER_BYTES = 5_000_000;

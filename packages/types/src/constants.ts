/** 1 ADA in lovelace. */
export const LOVELACE_PER_ADA = 1_000_000n;

/**
 * Flat service fee on a single-asset Aggro spend (list, buy, offer, …).
 * On-chain `paid_to_key` is `>=` this amount, so a bulk tx that pays
 * `BULK_TX_SERVICE_FEE` still satisfies every spent validator.
 */
export const TX_SERVICE_FEE = 2_000_000n;

/** Flat service fee when a transaction covers 2–10 assets (cart / bulk). */
export const BULK_TX_SERVICE_FEE = 10_000_000n;

/** Compile-time payout. Not an env var — must match the Aiken `service` parameter. */
export const SERVICE_ADDRESS =
  "addr1q9knw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fslm56p9";

/** Compile-time registry default. Not an env var — must match the Aiken `default_owner` parameter. */
export const DEFAULT_COLLECTION_OWNER =
  "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh";

/** Required owner X username on collection CMS (no @, no URL). */
export const DEFAULT_COLLECTION_TWITTER = "BenElferink";

export const THEME_STORAGE_KEY = "aggro-theme";

export const APP_ORIGIN_FALLBACK = "https://aggro.pro";

/** Max assets in one signed transaction (cart, bulk list/unlist/buy). */
export const BULK_TX_ASSET_CAP = 10;

/** Collection logo uploads. */
export const MAX_LOGO_BYTES = 1_500_000;
/** Collection banner uploads. */
export const MAX_BANNER_BYTES = 5_000_000;

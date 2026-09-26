import type { RawUtxo } from "./index.ts";
import {
  CNFTIO_ADDRESSES,
  CRASHR_ADDRESSES,
  FLIPR_ADDRESSES,
  GENESISHOUSE_ADDRESSES,
  JAMONBREAD_ADDRESSES,
  TOKENRIOT_ADDRESSES,
  TOKHUN_ADDRESSES,
  VENUE_ADDRESSES,
} from "@aggro/types";

/** Minimal JSON-decoded datums. Blockfrost `inline_datum` is CBOR hex; adapters map that first. */
export const jpgV2ListingFixture: RawUtxo = {
  address: VENUE_ADDRESSES["jpg-v2"],
  txHash: "a".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [{ unit: `${"b".repeat(56)}cafe`, quantity: "1" }],
  datum: {
    owner: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    payouts: [{ amount: "42000000" }],
  },
};

export const jpgV3ListingFixture: RawUtxo = {
  address: VENUE_ADDRESSES["jpg-v3"],
  txHash: "c".repeat(64),
  index: 1,
  lovelace: "2000000",
  assets: [{ unit: `${"d".repeat(56)}beef`, quantity: "1" }],
  datum: {
    owner: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    payouts: [{ amount: "100000000" }],
  },
};

export const wayupListingFixture: RawUtxo = {
  address: VENUE_ADDRESSES.wayup,
  txHash: "e".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [{ unit: `${"f".repeat(56)}00ab`, quantity: "1" }],
  datum: {
    owner: "addr1q9knw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fslm56p9",
    payouts: [{ amount: "55000000" }],
  },
};

export const fliprListingFixture: RawUtxo = {
  address: FLIPR_ADDRESSES[0],
  txHash: "3".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [{ unit: `${"a".repeat(56)}f11p`, quantity: "1" }],
  datum: {
    owner: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    payouts: [{ amount: "33000000" }],
  },
};

export const jamonbreadListingFixture: RawUtxo = {
  address: JAMONBREAD_ADDRESSES[0],
  txHash: "4".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [{ unit: `${"a".repeat(56)}0a0b`, quantity: "1" }],
  datum: {
    beneficier: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    amount: "77000000",
  },
};

export const crashrListingFixture: RawUtxo = {
  address: CRASHR_ADDRESSES[1],
  txHash: "5".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [{ unit: `${"c".repeat(56)}c9a1`, quantity: "1" }],
  datum: {
    owner: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    payouts: [{ amount: "91000000" }],
  },
};

export const tokhunListingFixture: RawUtxo = {
  address: TOKHUN_ADDRESSES[0],
  txHash: "6".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [{ unit: `${"b".repeat(56)}70kh`, quantity: "1" }],
  datum: {
    owner: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    price: "48000000",
  },
};

export const cnftioListingFixture: RawUtxo = {
  address: CNFTIO_ADDRESSES[2],
  txHash: "8".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [{ unit: `${"c".repeat(56)}c0f7`, quantity: "1" }],
  datum: {
    owner: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    payouts: [{ amount: "39000000" }],
  },
};

export const genesisHouseListingFixture: RawUtxo = {
  address: GENESISHOUSE_ADDRESSES[0],
  txHash: "9".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [{ unit: `${"d".repeat(56)}9e01`, quantity: "1" }],
  datum: {
    owner: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    payouts: [{ amount: "28000000" }],
  },
};

export const tokenRiotListingFixture: RawUtxo = {
  address: TOKENRIOT_ADDRESSES[0],
  txHash: "ab".repeat(32),
  index: 1,
  lovelace: "2000000",
  assets: [{ unit: `${"e".repeat(56)}7107`, quantity: "1" }],
  datum: {
    owner: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    payouts: [{ amount: "64000000" }],
  },
};

export const aggroAskFixture: RawUtxo = {
  address: "addr1w9aggroaskplaceholder00000000000000000000000000000000000",
  txHash: "2".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [{ unit: `${"a".repeat(56)}0003`, quantity: "1" }],
  datum: {
    seller: "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    price: "88000000",
  },
};

export const aggroAssetBidFixture: RawUtxo = {
  address: "addr1w9aggrobidplaceholder00000000000000000000000000000000000",
  txHash: "7".repeat(64),
  index: 0,
  lovelace: "2000000",
  assets: [],
  datum: {
    offeror: "addr_offeror",
    kind: "asset",
    policyId: "a".repeat(56),
    assetName: "416c706861",
    amount: "70000000",
  },
};

import {
  DEFAULT_COLLECTION_OWNER,
  DEFAULT_COLLECTION_TWITTER,
  SERVICE_ADDRESS,
  type AssetMedia,
  type CollectionRecord,
  type Listing,
  type Offer,
  type Sale,
  type Venue,
} from "@aggro/types";
import type { RankedCollection } from "./top-sold.ts";

export const HERO_POLICY = "a".repeat(56);
export const RELIC_POLICY = "b".repeat(56);
export const ION_POLICY = "c".repeat(56);

export type Catalog = {
  listings: Listing[];
  offers: Offer[];
  collections: CollectionRecord[];
  sales: Sale[];
  listingCount?: number;
  offerCount?: number;
  collectionBidCount?: number;
  topSold?: { 1: Sale[]; 7: Sale[]; 30: Sale[] };
  topCollections?: { 1: RankedCollection[]; 7: RankedCollection[]; 30: RankedCollection[] };
};

function art(
  seed: string,
  kind: "token" | "banner" | "logo" = "token",
): string {
  return `/api/art/${encodeURIComponent(seed)}?kind=${kind}`;
}

const CLASSES = ["Captain", "Scout", "Keeper", "Pulse", "Relic"] as const;
const PALETTES = ["Violet", "Ion", "Ash", "Gold", "Tide"] as const;

function chainTraits(
  name: string,
  policy: string,
): { description: string; traits: { trait: string; value: string }[] } {
  const series =
    policy === HERO_POLICY
      ? "Aggro Heroes"
      : policy === RELIC_POLICY
        ? "Relic Archive"
        : "Ion Vault";
  return {
    description: `CIP-25 metadata recorded on ${series}.`,
    traits: [
      { trait: "Collection", value: series },
      { trait: "Class", value: CLASSES[name.length % CLASSES.length] },
      {
        trait: "Palette",
        value: PALETTES[name.charCodeAt(0) % PALETTES.length],
      },
      { trait: "Name", value: name },
    ],
  };
}

function hoursAgo(hours: number): string {
  return new Date(Date.now() - hours * 3_600_000).toISOString();
}

function listing(opts: {
  id: string;
  venue: Venue;
  tx: string;
  index?: number;
  policy: string;
  assetName: string;
  name: string;
  price: string;
  listedHoursAgo: number;
  files?: AssetMedia[];
  quantity?: string;
}): Listing {
  const unit = `${opts.policy}${opts.assetName}`;
  const meta = chainTraits(opts.name, opts.policy);
  return {
    id: opts.id,
    venue: opts.venue,
    chain: "cardano",
    utxo: { txHash: opts.tx, index: opts.index ?? 0 },
    asset: {
      policyId: opts.policy,
      assetName: opts.assetName,
      unit,
      ...(opts.quantity ? { quantity: opts.quantity } : {}),
    },
    name: opts.name,
    image: art(unit),
    files: opts.files,
    priceLovelace: opts.price,
    seller: DEFAULT_COLLECTION_OWNER,
    collectionPolicyId: opts.policy,
    listedAt: hoursAgo(opts.listedHoursAgo),
    description: meta.description,
    traits: meta.traits,
  };
}

/** Fill CIP-25 attributes when a snapshot overlay omitted them. */
export function withListingMetadata(listing: Listing): Listing {
  if (listing.description && listing.traits?.length) return listing;
  const meta = chainTraits(listing.name, listing.asset.policyId);
  return {
    ...listing,
    description: listing.description ?? meta.description,
    traits: listing.traits?.length ? listing.traits : meta.traits,
  };
}

export function emptyCatalog(): Catalog {
  return { listings: [], offers: [], collections: [], sales: [] };
}

export function seedCatalog(): Catalog {
  const listings: Listing[] = [
    listing({
      id: "aggro:ask:1",
      venue: "aggro",
      tx: "11".repeat(32),
      policy: HERO_POLICY,
      assetName: "416c706861",
      name: "Alpha",
      price: "88000000",
      listedHoursAgo: 12,
      files: [
        {
          src: art(`${HERO_POLICY}416c706861-alt`),
          mime: "image/svg+xml",
          name: "Alternate",
        },
        {
          src: "/demo/interactive.html",
          mime: "text/html",
          name: "Interactive",
        },
        { src: "/demo/tone.wav", mime: "audio/wav", name: "Audio" },
      ],
    }),
    listing({
      id: "jpg-v3:ask:2",
      venue: "jpg-v3",
      tx: "22".repeat(32),
      policy: HERO_POLICY,
      assetName: "427261766f",
      name: "Bravo",
      price: "100000000",
      listedHoursAgo: 11,
    }),
    listing({
      id: "wayup:ask:3",
      venue: "wayup",
      tx: "33".repeat(32),
      index: 1,
      policy: RELIC_POLICY,
      assetName: "52656c6963",
      name: "Relic #1",
      price: "55000000",
      listedHoursAgo: 10,
    }),
    listing({
      id: "jpg-v2:ask:4",
      venue: "jpg-v2",
      tx: "44".repeat(32),
      policy: HERO_POLICY,
      assetName: "436861726c6965",
      name: "Charlie",
      price: "42000000",
      listedHoursAgo: 9,
    }),
    listing({
      id: "aggro:ask:5",
      venue: "aggro",
      tx: "45".repeat(32),
      policy: HERO_POLICY,
      assetName: "44656c7461",
      name: "Delta",
      price: "126000000",
      listedHoursAgo: 8,
    }),
    listing({
      id: "jpg-v3:ask:6",
      venue: "jpg-v3",
      tx: "46".repeat(32),
      policy: ION_POLICY,
      assetName: "496f6e31",
      name: "Ion 01",
      price: "210000000",
      listedHoursAgo: 7,
    }),
    listing({
      id: "jpg-v3:ask:7",
      venue: "jpg-v3",
      tx: "47".repeat(32),
      policy: RELIC_POLICY,
      assetName: "52656c696332",
      name: "Relic #2",
      price: "61000000",
      listedHoursAgo: 6,
    }),
    listing({
      id: "wayup:ask:8",
      venue: "wayup",
      tx: "48".repeat(32),
      policy: ION_POLICY,
      assetName: "496f6e32",
      name: "Ion 02",
      price: "175000000",
      listedHoursAgo: 5,
    }),
    listing({
      id: "flipr:ask:9",
      venue: "flipr",
      tx: "49".repeat(32),
      policy: RELIC_POLICY,
      assetName: "52656c696333",
      name: "Relic #3",
      price: "33000000",
      listedHoursAgo: 4,
    }),
    listing({
      id: "jamonbread:ask:10",
      venue: "jamonbread",
      tx: "4a".repeat(32),
      policy: HERO_POLICY,
      assetName: "4563686f",
      name: "Echo",
      price: "77000000",
      listedHoursAgo: 3,
    }),
    listing({
      id: "crashr:ask:11",
      venue: "crashr",
      tx: "4b".repeat(32),
      policy: ION_POLICY,
      assetName: "496f6e33",
      name: "Ion 03",
      price: "91000000",
      listedHoursAgo: 2,
    }),
    listing({
      id: "tokhun:ask:12",
      venue: "tokhun",
      tx: "4c".repeat(32),
      policy: RELIC_POLICY,
      assetName: "52656c696334",
      name: "Relic #4",
      price: "48000000",
      listedHoursAgo: 1,
    }),
    listing({
      id: "cnftio:ask:13",
      venue: "cnftio",
      tx: "4e".repeat(32),
      policy: HERO_POLICY,
      assetName: "466f7874726f74",
      name: "Foxtrot",
      price: "39000000",
      listedHoursAgo: 14,
    }),
    listing({
      id: "genesishouse:ask:14",
      venue: "genesishouse",
      tx: "4f".repeat(32),
      policy: ION_POLICY,
      assetName: "496f6e34",
      name: "Ion 04",
      price: "28000000",
      listedHoursAgo: 15,
    }),
    listing({
      id: "tokenriot:ask:15",
      venue: "tokenriot",
      tx: "50".repeat(32),
      policy: RELIC_POLICY,
      assetName: "52656c696335",
      name: "Relic #5",
      price: "64000000",
      listedHoursAgo: 16,
    }),
    listing({
      id: "aggro:ask:dust",
      venue: "aggro",
      tx: "4d".repeat(32),
      policy: ION_POLICY,
      assetName: "44757374",
      name: "Ion Dust",
      price: "2000000",
      listedHoursAgo: 13,
      quantity: "1000",
    }),
  ];

  const offers: Offer[] = [
    {
      id: "aggro:bid:col:1",
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: "55".repeat(32), index: 0 },
      kind: "collection",
      policyId: HERO_POLICY,
      amountLovelace: "35000000",
      offeror: DEFAULT_COLLECTION_OWNER,
    },
    {
      id: "aggro:bid:col:1b",
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: "57".repeat(32), index: 0 },
      kind: "collection",
      policyId: HERO_POLICY,
      amountLovelace: "28000000",
      offeror: SERVICE_ADDRESS,
    },
    {
      id: "aggro:bid:col:1c",
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: "58".repeat(32), index: 0 },
      kind: "collection",
      policyId: HERO_POLICY,
      amountLovelace: "22000000",
      offeror:
        "addr1q8lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fsbidc01",
    },
    {
      id: "jpg:bid:col:1d",
      venue: "jpg-v3",
      chain: "cardano",
      utxo: { txHash: "59".repeat(32), index: 0 },
      kind: "collection",
      policyId: HERO_POLICY,
      amountLovelace: "18000000",
      offeror:
        "addr1q7lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fsbidd02",
    },
    {
      id: "aggro:bid:col:1e",
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: "5a".repeat(32), index: 0 },
      kind: "collection",
      policyId: HERO_POLICY,
      amountLovelace: "12000000",
      offeror:
        "addr1q6lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fsbide03",
    },
    {
      id: "aggro:bid:asset:2",
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: "66".repeat(32), index: 0 },
      kind: "asset",
      policyId: HERO_POLICY,
      assetName: "416c706861",
      amountLovelace: "70000000",
      offeror:
        "addr1q4p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqoffer1",
    },
    {
      id: "aggro:bid:col:3",
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: "67".repeat(32), index: 0 },
      kind: "collection",
      policyId: ION_POLICY,
      amountLovelace: "150000000",
      offeror: DEFAULT_COLLECTION_OWNER,
    },
    {
      id: "aggro:bid:col:3b",
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: "68".repeat(32), index: 0 },
      kind: "collection",
      policyId: ION_POLICY,
      amountLovelace: "175000000",
      offeror: SERVICE_ADDRESS,
    },
  ];

  const collections: CollectionRecord[] = [
    {
      policyId: HERO_POLICY,
      chain: "cardano",
      title: "Aggro Heroes",
      description:
        "The flagship drop - P2P rares with collection bids on Aggro.",
      logo: art(HERO_POLICY, "logo"),
      banner: art(`${HERO_POLICY}-banner`, "banner"),
      socials: {
        website: "https://aggro.pro",
        twitter: DEFAULT_COLLECTION_TWITTER,
      },
      ownerAddress: DEFAULT_COLLECTION_OWNER,
      royaltyBps: 500,
      floorLovelace: "42000000",
      bestBidLovelace: "35000000",
      metadataStandard: "cip-25",
      firstMintAt: "2024-03-12T14:00:00.000Z",
      lastMintAt: "2025-01-08T18:30:00.000Z",
      policyLocked: true,
    },
    {
      policyId: RELIC_POLICY,
      chain: "cardano",
      title: "Relic Archive",
      description:
        "Listings sourced from third-party contracts. Migrate onto Aggro in one flow.",
      logo: art(RELIC_POLICY, "logo"),
      banner: art(`${RELIC_POLICY}-banner`, "banner"),
      socials: { twitter: DEFAULT_COLLECTION_TWITTER },
      ownerAddress: DEFAULT_COLLECTION_OWNER,
      royaltyBps: 200,
      floorLovelace: "55000000",
      metadataStandard: "cip-25",
      firstMintAt: "2023-11-02T09:00:00.000Z",
      lastMintAt: "2024-06-20T16:45:00.000Z",
      policyLocked: true,
    },
    {
      policyId: ION_POLICY,
      chain: "cardano",
      title: "Ion Vault",
      description:
        "High-voltage editions with Aggro listings and collection bids.",
      logo: art(ION_POLICY, "logo"),
      banner: art(`${ION_POLICY}-banner`, "banner"),
      socials: { twitter: DEFAULT_COLLECTION_TWITTER },
      ownerAddress: DEFAULT_COLLECTION_OWNER,
      royaltyBps: 300,
      floorLovelace: "175000000",
      bestBidLovelace: "175000000",
      metadataStandard: "cip-68",
      firstMintAt: "2025-08-01T12:00:00.000Z",
      lastMintAt: "2026-09-20T08:15:00.000Z",
      policyLocked: false,
    },
  ];

  const byName = (name: string) => listings.find((item) => item.name === name)!;
  const sale = (
    listing: Listing,
    id: string,
    hours: number,
    price: string,
  ): Sale => ({
    id,
    venue: listing.venue,
    chain: listing.chain,
    asset: listing.asset,
    name: listing.name,
    image: listing.image,
    priceLovelace: price,
    soldAt: hoursAgo(hours),
    collectionPolicyId: listing.collectionPolicyId,
  });

  const sales: Sale[] = [
    sale(byName("Delta"), "sale:24h:delta", 3, "210000000"),
    sale(byName("Ion 01"), "sale:24h:ion01", 5, "190000000"),
    sale(byName("Ion 02"), "sale:24h:ion02", 6, "160000000"),
    sale(byName("Bravo"), "sale:24h:bravo", 8, "125000000"),
    sale(byName("Alpha"), "sale:24h:alpha", 11, "96000000"),
    sale(byName("Alpha"), "sale:1y:alpha", 24 * 400, "42000000"),
    sale(byName("Ion 03"), "sale:24h:ion03", 14, "88000000"),
    sale(byName("Echo"), "sale:24h:echo", 18, "81000000"),
    sale(byName("Relic #2"), "sale:24h:relic2", 20, "72000000"),
    sale(byName("Relic #4"), "sale:24h:relic4", 21, "52000000"),
    sale(byName("Relic #3"), "sale:24h:relic3", 22, "45000000"),
    sale(byName("Charlie"), "sale:7d:charlie", 40, "300000000"),
    sale(byName("Relic #1"), "sale:30d:relic", 200, "400000000"),
  ];

  return { listings, offers, collections, sales };
}

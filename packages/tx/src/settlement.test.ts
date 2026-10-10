import { describe, expect, it } from "vitest";
import {
  BULK_TX_ASSET_CAP,
  BULK_TX_SERVICE_FEE,
  SERVICE_ADDRESS,
  TX_SERVICE_FEE,
  VENUE_ADDRESSES,
} from "@aggro/types";
import type { Listing, Offer, Payout, TxIntent, Venue } from "@aggro/types";
import {
  acceptOfferIntent,
  aggroServiceFee,
  buyIntent,
  cancelOfferIntent,
  collectionRoyalty,
  feeBreakdown,
  formatAda,
  listIntent,
  migrateIntent,
  offerIntent,
  parseRoyaltyBps,
  payoutSum,
  rejectOfferIntent,
  royaltyAmount,
  saleBuyerExtra,
  sellerProceeds,
  unlistIntent,
  updatePriceIntent,
} from "./index.ts";

const ADA = 1_000_000n;

const listing = (overrides: Partial<Listing> = {}): Listing => ({
  id: "1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  asset: {
    policyId: "p".repeat(56),
    assetName: "01",
    unit: `${"p".repeat(56)}01`,
  },
  name: "Hero",
  image: "",
  priceLovelace: "200000000",
  seller: "addr_seller",
  collectionPolicyId: "p".repeat(56),
  ...overrides,
});

const offer = (overrides: Partial<Offer> = {}): Offer => ({
  id: "o",
  venue: "aggro",
  chain: "cardano",
  utxo: { txHash: "cc", index: 0 },
  kind: "asset",
  policyId: "p".repeat(56),
  assetName: "01",
  amountLovelace: "70000000",
  offeror: "addr_offeror",
  ...overrides,
});

function sum(payouts: Payout[], label?: string): bigint {
  return payouts
    .filter((payout) => (label ? payout.label === label : true))
    .reduce((total, payout) => total + BigInt(payout.lovelace), 0n);
}

function prices(listings: Listing[]): bigint {
  return listings.reduce(
    (total, item) => total + BigInt(item.priceLovelace),
    0n,
  );
}

describe("fee primitives", () => {
  it("charges 2 ADA for one asset and 10 ADA for bulk", () => {
    expect(TX_SERVICE_FEE).toBe(2n * ADA);
    expect(BULK_TX_SERVICE_FEE).toBe(10n * ADA);
    expect(aggroServiceFee(1)).toBe(TX_SERVICE_FEE);
    expect(aggroServiceFee(2)).toBe(BULK_TX_SERVICE_FEE);
    expect(aggroServiceFee(10)).toBe(BULK_TX_SERVICE_FEE);
    expect(saleBuyerExtra()).toBe(TX_SERVICE_FEE);
    expect(saleBuyerExtra(3)).toBe(BULK_TX_SERVICE_FEE);
  });

  it("keeps royalty in 0–10000 bps and truncates toward zero", () => {
    expect(royaltyAmount(100n * ADA, 0n)).toBe(0n);
    expect(royaltyAmount(100n * ADA, 500n)).toBe(5n * ADA);
    expect(royaltyAmount(88n * ADA, 500n)).toBe(4_400_000n);
    expect(royaltyAmount(1n, 500n)).toBe(0n);
    expect(royaltyAmount(100n * ADA, 10_000n)).toBe(100n * ADA);
    expect(() => royaltyAmount(ADA, -1n)).toThrow(/0–10000/);
    expect(() => royaltyAmount(ADA, 10_001n)).toThrow(/0–10000/);
  });

  it("never lets the seller receive 0 lovelace after royalties", () => {
    expect(sellerProceeds(ADA, 0n)).toBe(ADA);
    expect(() => sellerProceeds(100n * ADA, 10_000n)).toThrow(
      /fees exceed price/,
    );
    expect(sellerProceeds(2n * ADA, 0n)).toBe(2n * ADA);
  });

  it("identity: seller + royalty = listed price; service is extra", () => {
    const cases: Array<[bigint, bigint]> = [
      [2n * ADA, 0n],
      [88n * ADA, 500n],
      [100n * ADA, 0n],
      [100n * ADA, 500n],
      [200n * ADA, 500n],
      [210n * ADA, 300n],
      [55n * ADA, 200n],
    ];
    for (const [price, bps] of cases) {
      const royalty = royaltyAmount(price, bps);
      const seller = sellerProceeds(price, bps);
      expect(seller + royalty).toBe(price);
      expect(saleBuyerExtra(1)).toBe(TX_SERVICE_FEE);
      expect(seller > 0n).toBe(true);
    }
  });

  it("formats ADA without trailing zeros and accepts string lovelace", () => {
    expect(formatAda(0n)).toBe("₳0");
    expect(formatAda(ADA)).toBe("₳1");
    expect(formatAda(4_400_000n)).toBe("₳4.4");
    expect(formatAda("83600000")).toBe("₳83.6");
    expect(formatAda(1n)).toBe("₳0.000001");
    expect(formatAda(99_999_999n)).toBe("₳99.999999");
    expect(formatAda(2_300n * ADA)).toBe("₳2.3k");
    expect(formatAda(1_150_000n * ADA)).toBe("₳1.15m");
    expect(formatAda(1_000n * ADA)).toBe("₳1k");
    expect(formatAda(ADA, "midnight")).toBe("◆1");
    expect(formatAda(ADA, "midnight")).toBe("◆1");
    expect(formatAda(2_300n * ADA, "midnight")).toBe("◆2.3k");
    expect(formatAda("83600000", "midnight")).toBe("◆83.6");
  });
});

describe("buy settlement conservation", () => {
  it("Aggro buy: seller keeps the listing minus royalties; 2 ADA service on top", () => {
    const item = listing({ priceLovelace: String(88n * ADA) });
    const intent = buyIntent([item], 500n, "addr_royalty");
    const royalty = royaltyAmount(88n * ADA, 500n);
    expect(sum(intent.payouts, "Seller")).toBe(83_600_000n);
    expect(sum(intent.payouts, "Collection royalties")).toBe(royalty);
    expect(sum(intent.payouts, "Aggro service fee")).toBe(TX_SERVICE_FEE);
    expect(sum(intent.payouts)).toBe(88n * ADA + TX_SERVICE_FEE);
    expect(
      intent.payouts.find((payout) => payout.label === "Aggro service fee")
        ?.address,
    ).toBe(SERVICE_ADDRESS);
    expect(
      intent.payouts.find((payout) => payout.label === "Collection royalties")
        ?.address,
    ).toBe("addr_royalty");
    expect(intent.payouts.every((payout) => BigInt(payout.lovelace) > 0n)).toBe(
      true,
    );
    expect(intent.payouts.some((payout) => payout.label?.includes("1%"))).toBe(
      false,
    );
  });

  it("does not create a royalty output when bps is 0", () => {
    const intent = buyIntent([listing()], 0n, "addr_royalty");
    expect(
      intent.payouts.some((payout) => payout.label === "Collection royalties"),
    ).toBe(false);
    expect(sum(intent.payouts, "Seller")).toBe(200n * ADA);
    expect(sum(intent.payouts)).toBe(200n * ADA + TX_SERVICE_FEE);
  });

  it("treats missing royalties as none and still settles", () => {
    expect(parseRoyaltyBps(undefined)).toBe(0n);
    expect(parseRoyaltyBps(null)).toBe(0n);
    expect(parseRoyaltyBps("")).toBe(0n);
    expect(royaltyAmount(200n * ADA)).toBe(0n);
    expect(sellerProceeds(200n * ADA, undefined)).toBe(200n * ADA);
    const omitted = buyIntent([listing()]);
    expect(
      omitted.payouts.some((payout) => payout.label === "Collection royalties"),
    ).toBe(false);
    expect(sum(omitted.payouts)).toBe(200n * ADA + TX_SERVICE_FEE);
    expect(
      collectionRoyalty(listing(), [
        { policyId: "p".repeat(56), ownerAddress: "addr_owner" },
      ]).bps,
    ).toBe(0n);
    expect(
      collectionRoyalty(listing(), [
        { policyId: "p".repeat(56), royaltyBps: 0, ownerAddress: "addr_owner" },
      ]).bps,
    ).toBe(0n);
    const zero = buyIntent([listing()], { bps: 0n, address: "addr_owner" });
    expect(
      zero.payouts.some((payout) => payout.label === "Collection royalties"),
    ).toBe(false);
    expect(sum(zero.payouts, "Seller")).toBe(200n * ADA);
  });

  it("accepts the { bps, address } royalty form", () => {
    const intent = buyIntent([listing({ priceLovelace: String(100n * ADA) })], {
      bps: 200n,
      address: "addr_policy_owner",
    });
    expect(sum(intent.payouts, "Collection royalties")).toBe(2n * ADA);
    expect(
      intent.payouts.find((payout) => payout.label === "Collection royalties")
        ?.address,
    ).toBe("addr_policy_owner");
  });

  it("charges 10 ADA once on a mixed Aggro + foreign cart", () => {
    const aggroItem = listing({
      id: "a",
      priceLovelace: String(88n * ADA),
      seller: "addr_alpha",
    });
    const foreign = listing({
      id: "b",
      venue: "cnftio",
      name: "Bravo",
      collectionPolicyId: "d".repeat(56),
      priceLovelace: String(100n * ADA),
      seller: "addr_bravo",
    });
    const intent = buyIntent([aggroItem, foreign], (item) =>
      collectionRoyalty(item, [
        {
          policyId: "p".repeat(56),
          royaltyBps: 500,
          ownerAddress: "addr_hero",
        },
        {
          policyId: "d".repeat(56),
          royaltyBps: 500,
          ownerAddress: "addr_hero",
        },
      ]),
    );
    expect(sum(intent.payouts, "Seller")).toBe(83_600_000n + 95n * ADA);
    expect(sum(intent.payouts, "Collection royalties")).toBe(
      4_400_000n + 5n * ADA,
    );
    expect(sum(intent.payouts, "Aggro service fee")).toBe(BULK_TX_SERVICE_FEE);
    expect(
      intent.payouts.filter((payout) => payout.label === "Aggro service fee"),
    ).toHaveLength(1);
    expect(sum(intent.payouts)).toBe(
      prices([aggroItem, foreign]) + BULK_TX_SERVICE_FEE,
    );
    expect(
      intent.notes.filter((note) => note.includes("third-party contract")),
    ).toHaveLength(1);
  });

  it("foreign-only single buy attaches 2 ADA service and never a seller tax", () => {
    const settled: Venue[] = ["flipr", "cnftio"];
    const blocked: Venue[] = [
      "jpg-v2",
      "jpg-v3",
      "wayup",
      "jamonbread",
      "crashr",
      "tokhun",
      "genesishouse",
      "tokenriot",
    ];
    for (const venue of blocked) {
      expect(() =>
        buyIntent([listing({ venue, priceLovelace: String(55n * ADA) })], 200n, "addr_relic"),
      ).toThrow(/not available/);
    }
    for (const venue of settled) {
      const intent = buyIntent(
        [listing({ venue, priceLovelace: String(55n * ADA) })],
        200n,
        "addr_relic",
      );
      expect(sum(intent.payouts, "Aggro service fee")).toBe(TX_SERVICE_FEE);
      expect(sum(intent.payouts, "Collection royalties")).toBe(1_100_000n);
      expect(sum(intent.payouts, "Seller")).toBe(53_900_000n);
      expect(sum(intent.payouts)).toBe(55n * ADA + TX_SERVICE_FEE);
      expect(
        intent.notes.some((note) => note.includes("third-party contract")),
      ).toBe(true);
      expect(
        intent.payouts.some((payout) => /1%|tax/i.test(payout.label ?? "")),
      ).toBe(false);
    }
  });

  it("unknown collection pays 0 royalty and does not invent an output", () => {
    const item = listing({ seller: "addr_seller" });
    const royalty = collectionRoyalty(item, []);
    expect(royalty).toEqual({ bps: 0n, address: "addr_seller" });
    const intent = buyIntent([item], (listingItem) =>
      collectionRoyalty(listingItem, []),
    );
    expect(
      intent.payouts.some((payout) => payout.label === "Collection royalties"),
    ).toBe(false);
  });

  it("bulk Aggro buys keep one 10 ADA service output", () => {
    const items = [
      listing({ id: "1", priceLovelace: String(88n * ADA) }),
      listing({ id: "2", name: "Delta", priceLovelace: String(126n * ADA) }),
    ];
    const intent = buyIntent(items, 500n, "addr_hero");
    expect(
      intent.payouts.filter((payout) => payout.label === "Aggro service fee"),
    ).toHaveLength(1);
    expect(sum(intent.payouts, "Aggro service fee")).toBe(BULK_TX_SERVICE_FEE);
    expect(sum(intent.payouts)).toBe(prices(items) + BULK_TX_SERVICE_FEE);
    expect(sum(intent.payouts, "Seller")).toBe(83_600_000n + 119_700_000n);
  });

  it("rejects empty, oversized, and insolvent buys", () => {
    expect(() => buyIntent([], 0n, "addr_royalty")).toThrow(/at least one/);
    expect(() =>
      buyIntent(
        Array.from({ length: BULK_TX_ASSET_CAP + 1 }, (_, index) =>
          listing({ id: String(index), priceLovelace: String(200n * ADA) }),
        ),
        0n,
        "addr_royalty",
      ),
    ).toThrow(String(BULK_TX_ASSET_CAP));
    expect(
      sum(
        buyIntent([listing({ priceLovelace: String(ADA) })], 0n, "x").payouts,
        "Seller",
      ),
    ).toBe(ADA);
    expect(() =>
      buyIntent([listing({ priceLovelace: String(100n * ADA) })], 10_000n, "x"),
    ).toThrow(/fees exceed price/);
  });

  it("never emits a 0-lovelace payout", () => {
    const intent = buyIntent(
      [listing({ priceLovelace: String(2n * ADA) })],
      0n,
      "addr_royalty",
    );
    expect(intent.payouts.every((payout) => BigInt(payout.lovelace) > 0n)).toBe(
      true,
    );
    expect(sum(intent.payouts, "Seller")).toBe(2n * ADA);
  });

  it("keeps a separate Seller output per listing even when the seller is the same", () => {
    const intent = buyIntent(
      [
        listing({
          id: "1",
          priceLovelace: String(88n * ADA),
          seller: "addr_same",
        }),
        listing({
          id: "2",
          priceLovelace: String(126n * ADA),
          seller: "addr_same",
        }),
      ],
      0n,
      "addr_royalty",
    );
    const sellers = intent.payouts.filter(
      (payout) => payout.label === "Seller",
    );
    expect(sellers).toHaveLength(2);
    expect(sellers.every((payout) => payout.address === "addr_same")).toBe(
      true,
    );
    expect(sum(intent.payouts)).toBe(214n * ADA + BULK_TX_SERVICE_FEE);
  });

  it("still emits a dust royalty output when 1 bps truncates above zero - the validator requires it", () => {
    const intent = buyIntent(
      [listing({ priceLovelace: String(2n * ADA) })],
      1n,
      "addr_dust",
    );
    expect(sum(intent.payouts, "Collection royalties")).toBe(200n);
    expect(
      intent.payouts.find((payout) => payout.label === "Collection royalties")
        ?.address,
    ).toBe("addr_dust");
  });
});

describe("other intents and service outputs", () => {
  it("list / unlist / migrate / offer charge 2 ADA on a single asset", () => {
    const item = listing();
    const listed = listIntent([
      { priceLovelace: item.priceLovelace, name: item.name },
    ]);
    const unlisted = unlistIntent([item]);
    const migrated = migrateIntent(listing({ venue: "cnftio" }));
    const offered = offerIntent(String(35n * ADA), {
      kind: "collection",
      policyId: item.collectionPolicyId,
    });
    for (const intent of [listed, unlisted, migrated]) {
      expect(intent.aggroService).toBe(true);
      expect(payoutSum(intent.payouts)).toBe(TX_SERVICE_FEE);
      expect(
        intent.payouts.find((payout) => payout.label === "Aggro service fee")
          ?.address,
      ).toBe(SERVICE_ADDRESS);
    }
    expect(
      listed.payouts.find((payout) => payout.label === "Ask"),
    ).toMatchObject({
      lovelace: item.priceLovelace,
      side: "info",
    });
    expect(
      unlisted.payouts.find((payout) => payout.label === "Ask")?.side,
    ).toBe("info");
    expect(
      migrated.payouts.find((payout) => payout.label === "Ask")?.side,
    ).toBe("info");
    expect(offered.aggroService).toBe(true);
    expect(payoutSum(offered.payouts)).toBe(35n * ADA + TX_SERVICE_FEE);
    expect(sum(offered.payouts, "Seller")).toBe(35n * ADA);
  });

  it("bulk list and unlist charge 10 ADA", () => {
    const items = [listing({ id: "1" }), listing({ id: "2", name: "Delta" })];
    expect(
      payoutSum(
        listIntent(
          items.map((item) => ({
            priceLovelace: item.priceLovelace,
            name: item.name,
          })),
        ).payouts,
      ),
    ).toBe(BULK_TX_SERVICE_FEE);
    expect(payoutSum(unlistIntent(items).payouts)).toBe(BULK_TX_SERVICE_FEE);
  });

  it("foreign unlist does not attach an Aggro service output", () => {
    const intent = unlistIntent([listing({ venue: "cnftio" })]);
    expect(intent.aggroService).toBe(false);
    expect(payoutSum(intent.payouts)).toBe(0n);
    expect(intent.payouts.find((payout) => payout.label === "Ask")?.side).toBe(
      "info",
    );
  });

  it("accept-offer credits the seller split and charges 2 ADA with no seller tax", () => {
    const intent = acceptOfferIntent(
      offer({ amountLovelace: String(70n * ADA) }),
      {
        sellerAddress: "addr_seller",
        royalty: { bps: 500n, address: "addr_royalty" },
      },
    );
    expect(payoutSum(intent.payouts)).toBe(TX_SERVICE_FEE);
    expect(payoutSum(intent.payouts, "credit")).toBe(66_500_000n);
    expect(payoutSum(intent.payouts, "info")).toBe(3_500_000n);
    expect(
      intent.payouts.find((payout) => payout.label === "Seller")?.side,
    ).toBe("credit");
    expect(
      intent.payouts.find((payout) => payout.label === "Collection royalties")
        ?.side,
    ).toBe("info");
    expect(
      intent.payouts.find((payout) => payout.label === "Aggro service fee")
        ?.address,
    ).toBe(SERVICE_ADDRESS);
    expect(intent.notes.some((note) => /tax|1%/i.test(note))).toBe(false);
  });

  it("foreign accept-offer does not attach an Aggro service output", () => {
    const intent = acceptOfferIntent(
      offer({ venue: "jpg-v3", amountLovelace: String(70n * ADA) }),
      {
        sellerAddress: "addr_seller",
      },
    );
    expect(intent.aggroService).toBe(false);
    expect(payoutSum(intent.payouts)).toBe(0n);
    expect(payoutSum(intent.payouts, "credit")).toBe(70n * ADA);
  });

  it("cancel-offer on Aggro returns ADA to the offeror in the notes and charges 2 ADA", () => {
    const intent = cancelOfferIntent(offer());
    expect(intent.aggroService).toBe(true);
    expect(payoutSum(intent.payouts)).toBe(TX_SERVICE_FEE);
    expect(
      intent.payouts.find((payout) => payout.label === "Returned to you"),
    ).toMatchObject({
      lovelace: offer().amountLovelace,
      side: "info",
    });
    expect(
      intent.notes.some((note) => note.toLowerCase().includes("offeror")),
    ).toBe(true);
  });

  it("rejects empty list/unlist, non-positive prices, and non-positive offers", () => {
    expect(() => listIntent([])).toThrow(/at least one/);
    expect(() => unlistIntent([])).toThrow(/at least one/);
    expect(() => updatePriceIntent(listing(), "0")).toThrow(/positive/);
    expect(() => updatePriceIntent(listing(), "-1")).toThrow(/positive/);
    expect(() =>
      offerIntent("0", {
        kind: "asset",
        policyId: "p".repeat(56),
        assetName: "01",
      }),
    ).toThrow(/positive/);
    expect(() => acceptOfferIntent(offer({ amountLovelace: "0" }))).toThrow(
      /positive/,
    );
    expect(() => rejectOfferIntent(offer({ amountLovelace: "0" }))).toThrow(
      /positive/,
    );
  });

  it("attaches Evolution operands on live list/buy/offer", () => {
    const listed = listIntent([
      { priceLovelace: "10000000", name: "x", unit: `${"p".repeat(56)}01` },
    ]);
    expect(listed.build).toMatchObject({ action: "list" });
    expect(buyIntent([listing()]).build).toMatchObject({ action: "buy" });
    expect(
      offerIntent("1000000", {
        kind: "asset",
        policyId: "p".repeat(56),
        assetName: "01",
      }).build,
    ).toMatchObject({ action: "offer" });
  });
});

describe("per-asset offers", () => {
  const policy = "p".repeat(56);
  const asset = {
    kind: "asset" as const,
    policyId: policy,
    assetName: "01",
    name: "Hero",
  };

  it("locks any positive amount against a named NFT", () => {
    const dust = offerIntent("1", asset);
    expect(dust.kind).toBe("offer");
    expect(dust.description).toBe("Offer on Hero");
    expect(
      dust.notes.some((note) => note.toLowerCase().includes("this nft")),
    ).toBe(true);
    expect(payoutSum(dust.payouts)).toBe(1n + TX_SERVICE_FEE);
    expect(sum(dust.payouts, "Seller")).toBe(1n);

    const fat = offerIntent(String(70n * ADA), asset);
    expect(fat.notes[0]).toMatch(/₳70/);
    expect(
      offerIntent(String(70n * ADA), asset, { chain: "midnight" }).notes[0],
    ).toMatch(/◆70/);
    expect(
      offerIntent(String(70n * ADA), asset, { chain: "midnight" }).notes[0],
    ).toMatch(/◆70/);
  });

  it("refuses an asset offer with no policy or asset name", () => {
    expect(() =>
      offerIntent("1000000", { kind: "asset", policyId: "", assetName: "01" }),
    ).toThrow(/policy/);
    expect(() =>
      offerIntent("1000000", {
        kind: "asset",
        policyId: policy,
        assetName: "",
      }),
    ).toThrow(/asset name/);
  });

  it("refuses the current holder placing an offer on their own NFT", () => {
    expect(() =>
      offerIntent(String(10n * ADA), asset, {
        offeror: "addr_seller",
        ownerAddress: "addr_seller",
      }),
    ).toThrow(/owner cannot place/);
    expect(() =>
      offerIntent(String(10n * ADA), asset, {
        offeror: "ADDR_SELLER",
        ownerAddress: "addr_seller",
      }),
    ).toThrow(/owner cannot place/);
    expect(
      offerIntent(String(10n * ADA), asset, {
        offeror: "addr_bidder",
        ownerAddress: "addr_seller",
      }).kind,
    ).toBe("offer");
  });

  it("keeps collection offers distinct from asset offers", () => {
    const collection = offerIntent(String(35n * ADA), {
      kind: "collection",
      policyId: policy,
    });
    expect(collection.description).toBe("Collection offer");
    expect(
      collection.notes.some((note) => /any nft under this policy/i.test(note)),
    ).toBe(true);
  });

  it("reject-offer refunds the offeror, charges 2 ADA on Aggro, and skips service on foreign bids", () => {
    const aggro = rejectOfferIntent(offer());
    expect(aggro.kind).toBe("reject-offer");
    expect(aggro.description).toBe("Reject asset offer");
    expect(aggro.aggroService).toBe(true);
    expect(payoutSum(aggro.payouts)).toBe(TX_SERVICE_FEE);
    expect(
      aggro.payouts.find((payout) => payout.label === "Returned to offeror")
        ?.side,
    ).toBe("info");
    expect(
      aggro.notes.some((note) => note.toLowerCase().includes("offeror")),
    ).toBe(true);
    expect(aggro.notes.some((note) => /holder/i.test(note))).toBe(true);

    const foreign = rejectOfferIntent(offer({ venue: "jpg-v3" }));
    expect(foreign.aggroService).toBe(false);
    expect(payoutSum(foreign.payouts)).toBe(0n);
    expect(
      foreign.payouts.find((payout) => payout.label === "Returned to offeror")
        ?.side,
    ).toBe("info");
  });

  it("does not allow collection offers to be rejected", () => {
    expect(() => rejectOfferIntent(offer({ kind: "collection" }))).toThrow(
      /accepted or canceled, not rejected/i,
    );
  });

  it("accept-offer still charges 2 ADA with no seller tax and names the asset path", () => {
    const intent = acceptOfferIntent(
      offer({ amountLovelace: String(70n * ADA) }),
      {
        sellerAddress: "addr_seller",
      },
    );
    expect(intent.description).toBe("Accept asset offer");
    expect(payoutSum(intent.payouts)).toBe(TX_SERVICE_FEE);
    expect(payoutSum(intent.payouts, "credit")).toBe(70n * ADA);
    expect(intent.notes.some((note) => /tax|1%/i.test(note))).toBe(false);
    expect(intent.notes.some((note) => /current holder/i.test(note))).toBe(
      true,
    );
  });

  it("does not pay a marketplace script on accept-offer", () => {
    const intent = acceptOfferIntent(
      offer({ amountLovelace: String(70n * ADA) }),
      {
        sellerAddress: VENUE_ADDRESSES["jpg-v3"],
      },
    );
    expect(
      intent.payouts.find((payout) => payout.label === "Seller")?.address,
    ).toBe("");
  });

  it("place-offer splits the lock like a buy plus the 2 ADA service fee", () => {
    const intent = offerIntent(String(70n * ADA), asset, {
      sellerAddress: "addr_seller",
      royalty: { bps: 500n, address: "addr_royalty" },
    });
    expect(sum(intent.payouts, "Seller")).toBe(66_500_000n);
    expect(sum(intent.payouts, "Collection royalties")).toBe(3_500_000n);
    expect(payoutSum(intent.payouts)).toBe(72n * ADA);
    expect(
      intent.payouts.find((payout) => payout.label === "Seller")?.side,
    ).toBeUndefined();
  });
});

describe("venue and quantity guards", () => {
  const policy = "p".repeat(56);
  const asset = {
    kind: "asset" as const,
    policyId: policy,
    assetName: "01",
    name: "Hero",
  };

  it("places asset and collection offers on Aggro even if a foreign venue is passed", () => {
    expect(
      offerIntent(String(10n * ADA), asset, { venue: "jpg-v2" }).venue,
    ).toBe("aggro");
    expect(
      offerIntent(String(10n * ADA), asset, { venue: "jamonbread" }).venue,
    ).toBe("aggro");
    expect(
      offerIntent(String(10n * ADA), asset, { venue: "crashr" }).venue,
    ).toBe("aggro");
    expect(
      offerIntent(String(10n * ADA), asset, { venue: "jpg-v3" }).venue,
    ).toBe("aggro");
    expect(
      offerIntent(
        String(10n * ADA),
        { kind: "collection", policyId: policy },
        { venue: "jpg-v2" },
      ).venue,
    ).toBe("aggro");
    expect(
      offerIntent(String(10n * ADA), asset).notes.some((note) =>
        /only this nft/i.test(note),
      ),
    ).toBe(true);
  });

  it("refuses burned assets and token offers", () => {
    const burned = listing({
      asset: {
        policyId: policy,
        assetName: "01",
        unit: `${policy}01`,
        quantity: "0",
      },
    });
    const token = listing({
      asset: {
        policyId: policy,
        assetName: "01",
        unit: `${policy}01`,
        quantity: "50",
      },
    });
    expect(() => buyIntent([burned])).toThrow(/burned/);
    expect(() =>
      listIntent([{ name: "Dust", priceLovelace: "2000000", quantity: "0" }]),
    ).toThrow(/burned/);
    expect(() => migrateIntent({ ...burned, venue: "cnftio" })).toThrow(
      /burned/,
    );
    expect(() =>
      offerIntent(String(10n * ADA), asset, { quantity: "50" }),
    ).toThrow(/NFT-only/);
    expect(
      buyIntent([token]).notes.some((note) =>
        /full token quantity/i.test(note),
      ),
    ).toBe(true);
    expect(
      listIntent([
        { name: "Dust", priceLovelace: "2000000", quantity: "1000" },
      ]).notes.some((note) => /full token quantity/i.test(note)),
    ).toBe(true);
  });

  it("migrates only from a third-party ask", () => {
    expect(() => migrateIntent(listing())).toThrow(/not available on Aggro/);
    expect(migrateIntent(listing({ venue: "cnftio" })).notes[0]).toMatch(/CNFT\.io/);
  });
});

describe("preview helper vs on-chain labels", () => {
  it("labels the service line Aggro service fee at 2 or 10 ADA", () => {
    expect(
      feeBreakdown({ aggroService: true, royaltyLovelace: 4_400_000n }).map(
        (line) => line.label,
      ),
    ).toEqual(["Aggro service fee", "Collection royalties"]);
    expect(feeBreakdown({ aggroService: true })[0]?.lovelace).toBe(
      TX_SERVICE_FEE.toString(),
    );
    expect(
      feeBreakdown({
        aggroService: true,
        serviceLovelace: BULK_TX_SERVICE_FEE,
      })[0]?.lovelace,
    ).toBe(BULK_TX_SERVICE_FEE.toString());
  });
});

describe("payout shape", () => {
  it("keeps lovelace as a decimal string so wallets never see bigint json", () => {
    const intent: TxIntent = buyIntent([listing()], 500n, "addr_royalty");
    for (const payout of intent.payouts) {
      expect(typeof payout.lovelace).toBe("string");
      expect(payout.lovelace).toMatch(/^[0-9]+$/);
    }
  });
});

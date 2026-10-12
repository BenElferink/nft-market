import { describe, expect, it } from "vitest";
import { collectionStockPath, type Listing, type Offer, type Sale } from "@aggro/types";
import {
  eventsFromOpen,
  eventsFromSpend,
  marketEventsToActivity,
  presentMarketEvents,
  slotToIso,
  spentOutputRemovals,
  withCollectionLogos,
  withRecordedSales,
  type SpendObservation,
  type TxOutput,
} from "./market-activity.ts";

const policy = "ab".repeat(28);
const unit = `${policy}01`;

function listing(overrides: Partial<Listing> = {}): Listing {
  return {
    id: "aggro:aa#0",
    venue: "aggro",
    chain: "cardano",
    utxo: { txHash: "aa", index: 0 },
    asset: { policyId: policy, assetName: "01", unit },
    name: "Alpha",
    image: "ipfs://a",
    priceLovelace: "50000000",
    seller: "addr_seller",
    collectionPolicyId: policy,
    ...overrides,
  };
}

function offer(overrides: Partial<Offer> = {}): Offer {
  return {
    id: "aggro-offer:cc#0",
    venue: "aggro",
    chain: "cardano",
    utxo: { txHash: "cc", index: 0 },
    kind: "asset",
    policyId: policy,
    assetName: "01",
    amountLovelace: "40000000",
    offeror: "addr_bid",
    ...overrides,
  };
}

function spend(overrides: Partial<SpendObservation> = {}): SpendObservation {
  return {
    txHash: "ff",
    spentAt: "2026-09-01T00:00:00.000Z",
    watch: new Set(["addr_script"]),
    spentListings: [],
    spentOffers: [],
    createdListings: [],
    createdOffers: [],
    outputs: [],
    ...overrides,
  };
}

function out(address: string, lovelace: bigint, units: string[] = []): TxOutput {
  return { address, lovelace, units };
}

describe("slotToIso", () => {
  it("maps the Shelley start slot on mainnet", () => {
    expect(slotToIso(4_492_800, "mainnet")).toBe("2020-07-29T21:44:51.000Z");
  });
});

describe("eventsFromOpen", () => {
  it("records a real ask and ignores a zero-price desk stub", () => {
    const events = eventsFromOpen({
      listings: [
        listing(),
        listing({ id: "asset:stub", seller: "", priceLovelace: "0", name: "Never Listed" }),
      ],
      offers: [offer({ kind: "collection", assetName: undefined, amountLovelace: "35000000" })],
      postedAt: () => "2026-08-01T00:00:00.000Z",
    });
    expect(events.map((event) => event.kind)).toEqual(["list", "bid"]);
    expect(events.some((event) => event.name === "Never Listed")).toBe(false);
    const labels = marketEventsToActivity(events, Date.parse("2026-09-01T00:00:00.000Z")).map(
      (event) => event.label,
    );
    expect(labels).toContain("Listed Alpha at ₳50");
    expect(labels).toContain("Collection bid ₳35");
    expect(labels.some((label) => label.includes("₳0"))).toBe(false);
  });

  it("shows the collection logo, then the latest mint, then the placeholder", () => {
    const bid = eventsFromOpen({
      listings: [],
      offers: [offer({ kind: "collection", assetName: undefined, amountLovelace: "35000000" })],
      postedAt: () => "2026-08-01T00:00:00.000Z",
    });
    expect(withCollectionLogos(bid, [{ policyId: policy, logo: "/media/heroes.png" }])[0]?.image).toBe(
      "/media/heroes.png",
    );
    expect(withCollectionLogos(bid, [{ policyId: policy, logo: "" }], { [policy]: "ipfs://mint" })[0]?.image).toBe(
      "https://gateway.pinata.cloud/ipfs/mint",
    );
    expect(withCollectionLogos(bid, [{ policyId: policy, logo: "" }])[0]?.image).toBe(collectionStockPath("logo"));
  });
});

describe("eventsFromSpend", () => {
  it("records the original list and a later sale", () => {
    const events = eventsFromSpend(
      spend({
        spentListings: [{ ...listing(), postedAt: "2026-08-01T00:00:00.000Z" }],
        outputs: [out("addr_buyer", 2_000_000n, [unit]), out("addr_seller", 50_000_000n)],
      }),
    );
    expect(events.map((event) => event.kind).sort()).toEqual(["list", "sale"]);
    expect(marketEventsToActivity(events).some((event) => event.label === "Sold Alpha for ₳50")).toBe(true);
  });

  it("records a sale when the NFT leaves and the payout is under 1 ADA", () => {
    const events = eventsFromSpend(
      spend({
        spentListings: [{ ...listing(), postedAt: "2026-08-01T00:00:00.000Z" }],
        outputs: [out("addr_buyer", 500_000n, [unit])],
      }),
    );
    expect(events.map((event) => event.kind).sort()).toEqual(["list", "sale"]);
  });

  it("records an unlist when the NFT returns to the seller", () => {
    const events = eventsFromSpend(
      spend({
        spentListings: [{ ...listing(), postedAt: "2026-08-01T00:00:00.000Z" }],
        outputs: [out("addr_seller", 2_000_000n, [unit])],
      }),
    );
    expect(events.map((event) => event.kind).sort()).toEqual(["list", "unlist"]);
  });

  it("records a price update and hides the continuation ask", () => {
    const next = listing({
      id: "aggro:bb#0",
      utxo: { txHash: "bb", index: 0 },
      priceLovelace: "80000000",
    });
    const events = eventsFromSpend(
      spend({
        spentListings: [{ ...listing(), postedAt: "2026-08-01T00:00:00.000Z" }],
        createdListings: [next],
        outputs: [out("addr_script", 2_000_000n, [unit])],
      }),
    );
    expect(events.map((event) => event.kind).sort()).toEqual(["list", "update-price"]);
    const labels = marketEventsToActivity(events).map((event) => event.label);
    expect(labels).toContain("Updated Alpha from ₳50 to ₳80");
    expect(labels.some((label) => label === "Listed Alpha at ₳80")).toBe(false);
  });

  it("records an asset bid and its accept, reject, or undo", () => {
    const posted = { ...offer(), postedAt: "2026-08-02T00:00:00.000Z" };
    const accept = eventsFromSpend(
      spend({
        txHash: "a1",
        spentOffers: [posted],
        outputs: [out("addr_bid", 2_000_000n, [unit])],
      }),
    );
    expect(accept.map((event) => event.kind).sort()).toEqual(["accept", "bid"]);

    const reject = eventsFromSpend(
      spend({
        txHash: "a2",
        spentOffers: [posted],
        spentListings: [listing()],
        createdListings: [listing({ id: "aggro:dd#0", utxo: { txHash: "dd", index: 0 } })],
        outputs: [out("addr_holder", 2_000_000n, [unit]), out("addr_bid", 40_000_000n)],
      }),
    );
    expect(reject.map((event) => event.kind)).toContain("reject");

    const undone = eventsFromSpend(
      spend({
        txHash: "a3",
        spentOffers: [posted],
        outputs: [out("addr_bid", 40_000_000n)],
      }),
    );
    expect(undone.map((event) => event.kind).sort()).toEqual(["bid", "cancel"]);
    expect(marketEventsToActivity(undone).some((event) => event.label.startsWith("Undid bid"))).toBe(true);
  });

  it("drops a sale when the same transaction accepted the bid", () => {
    const sale = eventsFromSpend(
      spend({
        txHash: "fill",
        spentListings: [{ ...listing(), postedAt: "2026-08-01T00:00:00.000Z" }],
        outputs: [out("addr_bid", 2_000_000n, [unit]), out("addr_seller", 40_000_000n)],
      }),
    );
    const accept = eventsFromSpend(
      spend({
        txHash: "fill",
        spentOffers: [{ ...offer(), postedAt: "2026-08-02T00:00:00.000Z" }],
        outputs: [out("addr_bid", 2_000_000n, [unit])],
      }),
    );
    const visible = presentMarketEvents([...sale, ...accept]);
    expect(visible.some((event) => event.kind === "sale")).toBe(false);
    expect(visible.some((event) => event.kind === "accept")).toBe(true);
  });
});

describe("spentOutputRemovals", () => {
  it("deletes a sold listing and leaves the buyer's output in place", () => {
    const tx = spend({
      txHash: "sale",
      spentListings: [{ ...listing(), postedAt: "2026-08-01T00:00:00.000Z" }],
      outputs: [out("addr_buyer", 2_000_000n, [unit]), out("addr_seller", 50_000_000n)],
    });
    expect(eventsFromSpend(tx).map((event) => event.kind)).toContain("sale");
    expect(spentOutputRemovals(tx)).toEqual({ listingIds: [listing().id], offerIds: [] });
  });

  it("deletes an unlisted ask", () => {
    const tx = spend({
      txHash: "unlist",
      spentListings: [{ ...listing(), postedAt: "2026-08-01T00:00:00.000Z" }],
      outputs: [out("addr_seller", 2_000_000n, [unit])],
    });
    expect(eventsFromSpend(tx).map((event) => event.kind)).toContain("unlist");
    expect(spentOutputRemovals(tx).listingIds).toEqual([listing().id]);
  });

  it("deletes a cancelled bid", () => {
    const posted = { ...offer(), postedAt: "2026-08-02T00:00:00.000Z" };
    const tx = spend({
      txHash: "cancel",
      spentOffers: [posted],
      outputs: [out("addr_bid", 40_000_000n)],
    });
    expect(eventsFromSpend(tx).map((event) => event.kind)).toContain("cancel");
    expect(spentOutputRemovals(tx)).toEqual({ listingIds: [], offerIds: [posted.id] });
  });

  it("deletes a same-price replacement even when that spend emits no sale or unlist", () => {
    const previous = listing({ id: "old" });
    const next = listing({ id: "new", utxo: { txHash: "bb", index: 1 } });
    const tx = spend({
      txHash: "replace",
      spentListings: [previous],
      createdListings: [next],
      outputs: [out("addr_script", 2_000_000n, [unit])],
    });
    const kinds = eventsFromSpend(tx).map((event) => event.kind);
    expect(kinds).not.toContain("sale");
    expect(kinds).not.toContain("unlist");
    expect(spentOutputRemovals(tx).listingIds).toEqual(["old"]);
    expect(spentOutputRemovals(tx).listingIds).not.toContain("new");
  });
});

describe("withRecordedSales", () => {
  it("keeps a stored sale once and adds sales the activity log has not caught up to", () => {
    const recorded = eventsFromSpend(
      spend({
        txHash: "known",
        spentListings: [{ ...listing(), postedAt: "2026-08-01T00:00:00.000Z" }],
        outputs: [out("addr_buyer", 2_000_000n, [unit]), out("addr_seller", 50_000_000n)],
      }),
    );
    const older: Sale = {
      id: "sale:older",
      venue: "aggro",
      chain: "cardano",
      asset: listing().asset,
      name: "Alpha",
      image: "",
      priceLovelace: "20000000",
      soldAt: "2026-07-01T00:00:00.000Z",
      collectionPolicyId: policy,
    };
    const merged = withRecordedSales(recorded, [
      older,
      {
        ...older,
        id: "sale:known",
        priceLovelace: "50000000",
        soldAt: "2026-09-01T00:00:00.000Z",
      },
    ]);
    const sales = merged.filter((event) => event.kind === "sale");
    expect(sales).toHaveLength(2);
    expect(sales.map((event) => event.txHash).sort()).toEqual(["known", "older"]);
  });
});

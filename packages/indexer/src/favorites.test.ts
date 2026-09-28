import { describe, expect, it } from "vitest";
import type { Listing } from "@aggro/types";
import type { AssetMetaDoc } from "./firebase.ts";
import { chooseFavoriteListing, dedupeFavorites } from "./favorites.ts";

function ask(over: Partial<Listing> & Pick<Listing, "id" | "priceLovelace">): Listing {
  return {
    venue: "jpg-v3",
    chain: "cardano",
    utxo: { txHash: "ab", index: 0 },
    asset: {
      policyId: "a".repeat(56),
      assetName: "01",
      unit: `${"a".repeat(56)}01`,
    },
    name: "Hero",
    image: "",
    seller: "addr_seller",
    collectionPolicyId: "a".repeat(56),
    ...over,
  };
}

const ref = { chain: "cardano" as const, unit: `${"a".repeat(56)}01` };

describe("chooseFavoriteListing", () => {
  it("keeps the cheapest live ask", () => {
    const cheap = ask({ id: "cheap", priceLovelace: "1000000", name: "Cheap" });
    const dear = ask({ id: "dear", priceLovelace: "9000000", name: "Dear" });
    expect(chooseFavoriteListing(ref, [dear, cheap]).id).toBe("cheap");
  });

  it("ignores a zero-price stub when an ask exists", () => {
    const held = ask({ id: "held", priceLovelace: "0", seller: "", name: "Held" });
    const live = ask({ id: "live", priceLovelace: "5000000" });
    expect(chooseFavoriteListing(ref, [held, live]).id).toBe("live");
  });

  it("uses stored metadata when nothing is listed", () => {
    const meta = {
      unit: ref.unit,
      chain: "cardano",
      name: "Spoopy",
      image: "ipfs://pic",
    } as AssetMetaDoc;
    const listing = chooseFavoriteListing(ref, [], meta);
    expect(listing.name).toBe("Spoopy");
    expect(listing.image).toBe("ipfs://pic");
    expect(listing.priceLovelace).toBe("0");
    expect(listing.seller).toBe("");
  });

  it("names an unknown unit from its asset name", () => {
    const listing = chooseFavoriteListing(ref, []);
    expect(listing.name.length).toBeGreaterThan(0);
    expect(listing.asset.unit).toBe(ref.unit);
    expect(listing.seller).toBe("");
  });
});

describe("dedupeFavorites", () => {
  it("drops blank units and repeats, and keeps order", () => {
    const rows = dedupeFavorites([
      { chain: "cardano", unit: `${"b".repeat(56)}aa` },
      { chain: "cardano", unit: "zz" },
      { chain: "cardano", unit: `${"B".repeat(56)}AA` },
      { chain: "midnight", unit: `${"b".repeat(56)}aa` },
    ]);
    expect(rows).toEqual([
      { chain: "cardano", unit: `${"b".repeat(56)}aa` },
      { chain: "midnight", unit: `${"b".repeat(56)}aa` },
    ]);
  });
});

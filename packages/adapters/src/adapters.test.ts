import { describe, expect, it } from "vitest";
import { DEFAULT_COLLECTION_OWNER, SERVICE_ADDRESS, TX_SERVICE_FEE, VENUE_ADDRESSES } from "@aggro/types";
import { adapters, adapterForAddress, adaptersForChain } from "./index.ts";
import {
  aggroAskFixture,
  aggroAssetBidFixture,
  cnftioListingFixture,
  crashrListingFixture,
  fliprListingFixture,
  genesisHouseListingFixture,
  jamonbreadListingFixture,
  jpgV2ListingFixture,
  jpgV3ListingFixture,
  tokenRiotListingFixture,
  tokhunListingFixture,
  wayupListingFixture,
} from "./fixtures.ts";

describe("venue adapters", () => {
  it("decodes a JPG v2 listing price from payouts", () => {
    const listing = adapters["jpg-v2"].decodeListing(jpgV2ListingFixture);
    expect(listing?.priceLovelace).toBe("42000000");
    expect(listing?.venue).toBe("jpg-v2");
    expect(listing?.chain).toBe("cardano");
    expect(listing?.asset.policyId).toHaveLength(56);
    expect(listing?.seller).toBe(DEFAULT_COLLECTION_OWNER);
    expect(listing?.seller).not.toBe(jpgV2ListingFixture.address);
  });

  it("decodes a listing price from Blockfrost inline_datum CBOR", () => {
    const listing = adapters["jpg-v2"].decodeListing({
      ...jpgV2ListingFixture,
      datum: "d8799f9fd8799f1a0280de80ffffff",
    });
    expect(listing?.priceLovelace).toBe("42000000");
  });

  it("builds a JPG buy that does not rewrite third-party payouts", () => {
    const listing = adapters["jpg-v3"].decodeListing(jpgV3ListingFixture);
    expect(listing).not.toBeNull();
    const intent = adapters["jpg-v3"].buildBuy(listing!, 500n, "addr_royalty");
    expect(intent.notes.some((n) => n.includes("third-party contract"))).toBe(true);
    expect(intent.payouts.find((p) => p.label === "Aggro service fee")?.lovelace).toBe(
      TX_SERVICE_FEE.toString(),
    );
  });

  it("migrates a third-party listing onto Aggro", () => {
    const listing = adapters.wayup.decodeListing(wayupListingFixture);
    const intent = adapters.wayup.buildMigrate(listing!);
    expect(intent.kind).toBe("migrate");
    expect(intent.description).toContain("onto Aggro");
    expect(intent.aggroService).toBe(true);
  });

  it("unlists from the source venue", () => {
    const listing = adapters["jpg-v2"].decodeListing(jpgV2ListingFixture);
    const intent = adapters["jpg-v2"].buildUnlist(listing!);
    expect(intent.kind).toBe("unlist");
    expect(intent.notes[0]).toContain("JPG Store");
  });

  it("decodes Flipr, Jam on Bread, Crashr, Tokhun, CNFT.io, Genesis House, and Token Riot listings", () => {
    expect(adapters.flipr.decodeListing(fliprListingFixture)?.priceLovelace).toBe("33000000");
    expect(adapters.jamonbread.decodeListing(jamonbreadListingFixture)?.priceLovelace).toBe("77000000");
    expect(adapters.crashr.decodeListing(crashrListingFixture)?.venue).toBe("crashr");
    expect(adapters.tokhun.decodeListing(tokhunListingFixture)?.priceLovelace).toBe("48000000");
    expect(adapters.cnftio.decodeListing(cnftioListingFixture)?.priceLovelace).toBe("39000000");
    expect(adapters.genesishouse.decodeListing(genesisHouseListingFixture)?.venue).toBe("genesishouse");
    expect(adapters.tokenriot.decodeListing(tokenRiotListingFixture)?.priceLovelace).toBe("64000000");
  });

  it("skips listings when datum price is missing instead of using min-ADA", () => {
    expect(
      adapters.flipr.decodeListing({
        ...fliprListingFixture,
        datum: undefined,
      }),
    ).toBeNull();
    expect(
      adapters.cnftio.decodeListing({
        ...cnftioListingFixture,
        datum: undefined,
      }),
    ).toBeNull();
    expect(
      adapters["jpg-v2"].decodeListing({
        ...jpgV2ListingFixture,
        datum: undefined,
      }),
    ).toBeNull();
  });

  it("resolves adapters for Wayup stake variants and CNFT.io scripts", () => {
    expect(adapterForAddress(VENUE_ADDRESSES.wayup)?.venue).toBe("wayup");
    expect(
      adapterForAddress(
        "addr1zxnk7racqx3f7kg7npc4weggmpdskheu8pm57egr9av0mtwnqgzujmzrm0fg8l869kgq5p3jj09a6f88qtcwga9we20q0d25pg",
      )?.venue,
    ).toBe("wayup");
    expect(adapterForAddress(VENUE_ADDRESSES["cnftio-v3"])?.venue).toBe("cnftio");
    expect(adapterForAddress(VENUE_ADDRESSES.genesishouse)?.venue).toBe("genesishouse");
    expect(adapterForAddress(VENUE_ADDRESSES.tokenriot)?.venue).toBe("tokenriot");
  });

  it("does not treat a marketplace script as the listing seller", () => {
    const listing = adapters["jpg-v3"].decodeListing({
      ...jpgV3ListingFixture,
      datum: { owner: VENUE_ADDRESSES["jpg-v3"], payouts: [{ amount: "100000000" }] },
    });
    expect(listing?.seller).toBe("unknown");
  });

  it("charges Aggro sale service on our Ask", () => {
    const listing = adapters.aggro.decodeListing(aggroAskFixture);
    const intent = adapters.aggro.buildBuy(
      listing!,
      0n,
      "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    );
    expect(intent.payouts.find((p) => p.label === "Aggro service fee")?.lovelace).toBe(
      TX_SERVICE_FEE.toString(),
    );
    expect(intent.payouts.some((p) => p.label === "Seller 1% tax")).toBe(false);
  });

  it("builds an Aggro buy with no royalties at all", () => {
    const listing = adapters.aggro.decodeListing(aggroAskFixture)!;
    const intent = adapters.aggro.buildBuy(listing);
    expect(intent.payouts.some((payout) => payout.label === "Collection royalties")).toBe(false);
    const paid = intent.payouts.reduce((sum, payout) => sum + BigInt(payout.lovelace), 0n);
    expect(paid).toBe(BigInt(listing.priceLovelace) + TX_SERVICE_FEE);
  });

  it("decodes a per-asset Aggro bid with the locked amount and asset name", () => {
    const offer = adapters.aggro.decodeOffer(aggroAssetBidFixture);
    expect(offer?.kind).toBe("asset");
    expect(offer?.assetName).toBe("416c706861");
    expect(offer?.policyId).toBe("a".repeat(56));
    expect(offer?.amountLovelace).toBe("70000000");
    expect(offer?.offeror).toBe("addr_offeror");
  });
});

describe("adapter buy settlement", () => {
  const royaltyAddr = "addr_royalty";
  const royaltyBps = 500n;

  it("Aggro Ask: seller keeps the listing minus royalties, 2 ADA on top", () => {
    const listing = adapters.aggro.decodeListing(aggroAskFixture)!;
    const intent = adapters.aggro.buildBuy(listing, royaltyBps, royaltyAddr);
    const price = BigInt(listing.priceLovelace);
    const paid = intent.payouts.reduce((sum, payout) => sum + BigInt(payout.lovelace), 0n);
    expect(paid).toBe(price + TX_SERVICE_FEE);
    expect(intent.payouts.find((payout) => payout.label === "Aggro service fee")).toEqual(
      expect.objectContaining({
        address: SERVICE_ADDRESS,
        lovelace: TX_SERVICE_FEE.toString(),
      }),
    );
    expect(intent.payouts.find((payout) => payout.label === "Collection royalties")?.address).toBe(
      royaltyAddr,
    );
    expect(intent.payouts.every((payout) => BigInt(payout.lovelace) > 0n)).toBe(true);
    expect(intent.payouts.some((payout) => /1%|tax/i.test(payout.label ?? ""))).toBe(false);
  });

  it("every third-party venue honors royalties without a seller tax", () => {
    const fixtures = [
      adapters["jpg-v2"].decodeListing(jpgV2ListingFixture),
      adapters["jpg-v3"].decodeListing(jpgV3ListingFixture),
      adapters.wayup.decodeListing(wayupListingFixture),
      adapters.flipr.decodeListing(fliprListingFixture),
      adapters.jamonbread.decodeListing(jamonbreadListingFixture),
      adapters.crashr.decodeListing(crashrListingFixture),
      adapters.tokhun.decodeListing(tokhunListingFixture),
      adapters.cnftio.decodeListing(cnftioListingFixture),
      adapters.genesishouse.decodeListing(genesisHouseListingFixture),
      adapters.tokenriot.decodeListing(tokenRiotListingFixture),
    ];
    for (const listing of fixtures) {
      expect(listing).not.toBeNull();
      const intent = adapters[listing!.venue].buildBuy(listing!, royaltyBps, royaltyAddr);
      const price = BigInt(listing!.priceLovelace);
      const paid = intent.payouts.reduce((sum, payout) => sum + BigInt(payout.lovelace), 0n);
      expect(paid).toBe(price + TX_SERVICE_FEE);
      expect(intent.payouts.find((payout) => payout.label === "Aggro service fee")?.lovelace).toBe(
        TX_SERVICE_FEE.toString(),
      );
      expect(intent.notes.some((note) => note.includes("third-party contract"))).toBe(true);
    }
  });

  it("decodes token quantities and skips burned UTxOs", () => {
    const token = adapters["jpg-v3"].decodeListing({
      ...jpgV3ListingFixture,
      assets: [{ unit: `${"d".repeat(56)}beef`, quantity: "50" }],
    });
    expect(token?.asset.quantity).toBe("50");
    expect(
      adapters["jpg-v3"].decodeListing({
        ...jpgV3ListingFixture,
        assets: [{ unit: `${"d".repeat(56)}beef`, quantity: "0" }],
      }),
    ).toBeNull();
  });

  it("builds new offers on Aggro from any adapter", () => {
    const target = { kind: "asset" as const, policyId: "b".repeat(56), assetName: "cafe" };
    expect(adapters["jpg-v2"].buildOffer("10000000", target).venue).toBe("aggro");
    expect(adapters.jamonbread.buildOffer("10000000", target).venue).toBe("aggro");
    expect(adapters.crashr.buildOffer("10000000", target).venue).toBe("aggro");
    expect(adapters["jpg-v3"].buildOffer("10000000", target).venue).toBe("aggro");
    expect(adapters.cnftio.buildOffer("10000000", target).venue).toBe("aggro");
    expect(adapters.genesishouse.buildOffer("10000000", target).venue).toBe("aggro");
    expect(adapters.tokenriot.buildOffer("10000000", target).venue).toBe("aggro");
  });

  it("does not turn an ask into a bid", () => {
    const asks = [
      jpgV2ListingFixture,
      jpgV3ListingFixture,
      wayupListingFixture,
      fliprListingFixture,
      jamonbreadListingFixture,
      crashrListingFixture,
      tokhunListingFixture,
      cnftioListingFixture,
      genesisHouseListingFixture,
      tokenRiotListingFixture,
    ];
    for (const utxo of asks) {
      const venue = adapterForAddress(utxo.address)!.venue;
      expect(adapters[venue].decodeOffer(utxo), venue).toBeNull();
    }
    expect(
      adapters.jamonbread.decodeOffer({
        ...jamonbreadListingFixture,
        address: VENUE_ADDRESSES["jamonbread-ib"],
        datum: {
          policyId: "a".repeat(56),
          assetName: "0a0b",
          amount: "77000000",
          beneficier: "addr_seller",
        },
      }),
    ).toBeNull();
    expect(
      adapters.cnftio.decodeOffer({
        ...cnftioListingFixture,
        datum: { policyId: "a".repeat(56), amount: "1000000", owner: "addr_seller" },
      }),
    ).toBeNull();
  });

  it("decodes existing bids on venues that watch an offer script", () => {
    const utxo = {
      address: VENUE_ADDRESSES["jpg-v2-offers-v1"],
      txHash: "bb".repeat(32),
      index: 0,
      lovelace: "10000000",
      assets: [] as Array<{ unit: string; quantity: string }>,
      datum: { policyId: "b".repeat(56), assetName: "cafe", amount: "10000000", owner: "addr_offeror" },
    };
    const jpg = adapters["jpg-v2"].decodeOffer(utxo);
    expect(jpg?.venue).toBe("jpg-v2");
    expect(jpg?.amountLovelace).toBe("10000000");
    expect(jpg?.offeror).toBe("addr_offeror");
    const jam = adapters.jamonbread.decodeOffer({
      ...utxo,
      address: VENUE_ADDRESSES["jamonbread-offer"],
    });
    expect(jam?.venue).toBe("jamonbread");
    expect(jam?.amountLovelace).toBe("10000000");
  });

  it("exposes venue adapters only for Cardano", () => {
    expect(adaptersForChain("cardano")).toBe(adapters);
    expect(adaptersForChain("midnight")).toBeNull();
    expect(adaptersForChain("midnight")).toBeNull();
  });
});

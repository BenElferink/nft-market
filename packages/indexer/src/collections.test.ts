import { describe, expect, it } from "vitest";
import {
  assetNameStem,
  collectionTitleFromAssetNames,
  derivedCollectionMedia,
  derivedCollectionTitle,
  mergeCollectionCms,
  mergeCollectionDerived,
  namesForCollectionTitle,
  synthesizeCollections,
} from "./collections.ts";
import { emptyCatalog } from "./seed.ts";
import { SERVICE_ADDRESS } from "@aggro/types";

describe("synthesizeCollections", () => {
  it("groups policies from listings and keeps CMS title", () => {
    const policy = "ab".repeat(28);
    const catalog = emptyCatalog();
    catalog.listings = [
      {
        id: "1",
        venue: "jpg-v3",
        chain: "cardano",
        utxo: { txHash: "aa", index: 0 },
        asset: { policyId: policy, assetName: "01", unit: `${policy}01` },
        name: "SpaceBud #1",
        image: "https://ipfs.io/ipfs/QmA",
        priceLovelace: "50000000",
        seller: "addr",
        collectionPolicyId: policy,
      },
      {
        id: "2",
        venue: "jpg-v3",
        chain: "cardano",
        utxo: { txHash: "bb", index: 0 },
        asset: { policyId: policy, assetName: "02", unit: `${policy}02` },
        name: "SpaceBud #2",
        image: "",
        priceLovelace: "40000000",
        seller: "addr",
        collectionPolicyId: policy,
      },
    ];
    catalog.collections = [
      {
        policyId: policy,
        title: "SpaceBudz",
        description: "CMS",
        logo: "/media/logo",
        banner: "/media/banner",
        socials: { twitter: "spacebudz" },
        ownerAddress: SERVICE_ADDRESS,
        royaltyBps: 200,
      },
    ];
    const [row] = synthesizeCollections(catalog);
    expect(row?.title).toBe("SpaceBudz");
    expect(row?.floorLovelace).toBe("40000000");
    expect(row?.logo).toBe("/media/logo");
    expect(row?.description).toBe("CMS");
  });

  it("owner CMS merge does not clobber derived stats", () => {
    const policy = "ab".repeat(28);
    const existing = {
      policyId: policy,
      title: "SpaceBudz",
      description: "CMS",
      logo: "/media/logo",
      banner: "/media/banner",
      socials: { twitter: "spacebudz" },
      ownerAddress: SERVICE_ADDRESS,
      royaltyBps: 200,
      floorLovelace: "40000000",
      volumeLovelace: "120000000",
      assetsComplete: true,
    };
    const saved = mergeCollectionCms(existing, { ...existing, title: "Renamed", floorLovelace: "1" });
    expect(saved.title).toBe("Renamed");
    expect(saved.floorLovelace).toBe("40000000");
    expect(saved.volumeLovelace).toBe("120000000");
    expect(saved.royaltyBps).toBe(200);
    expect(saved.assetsComplete).toBe(true);
  });

  it("clears stale floor when no live asks remain", () => {
    const policy = "ff".repeat(28);
    const catalog = emptyCatalog();
    catalog.collections = [
      {
        policyId: policy,
        title: "Stale Floor",
        description: "",
        logo: "",
        banner: "",
        socials: {},
        ownerAddress: SERVICE_ADDRESS,
        floorLovelace: "40000000",
      },
    ];
    const [row] = synthesizeCollections(catalog);
    expect(row?.floorLovelace).toBeUndefined();
  });

  it("ignores desk stubs without a seller when computing floor", () => {
    const policy = "ee".repeat(28);
    const catalog = emptyCatalog();
    catalog.listings = [
      {
        id: "stub",
        venue: "aggro",
        chain: "cardano",
        utxo: { txHash: "aa", index: 0 },
        asset: { policyId: policy, assetName: "01", unit: `${policy}01` },
        name: "Asset #1",
        image: "",
        priceLovelace: "40000000",
        seller: "",
        collectionPolicyId: policy,
      },
    ];
    const [row] = synthesizeCollections(catalog);
    expect(row?.floorLovelace).toBeUndefined();
  });

  it("does not persist listing images or generated art on collection docs", () => {
    const policy = "cd".repeat(28);
    const catalog = emptyCatalog();
    catalog.listings = [
      {
        id: "1",
        venue: "jpg-v3",
        chain: "cardano",
        utxo: { txHash: "aa", index: 0 },
        asset: { policyId: policy, assetName: "01", unit: `${policy}01` },
        name: "SpaceBud #1",
        image: "https://ipfs.io/ipfs/QmA",
        priceLovelace: "50000000",
        seller: "addr",
        collectionPolicyId: policy,
      },
    ];
    const [row] = synthesizeCollections(catalog);
    expect(row?.logo).toBe("");
    expect(row?.banner).toBe("");
  });

  it("keeps catalogCursorSlot from moving backward", () => {
    const policy = "00".repeat(28);
    const existing = {
      policyId: policy,
      title: "X",
      description: "",
      logo: "",
      banner: "",
      socials: {},
      ownerAddress: SERVICE_ADDRESS,
      catalogCursorSlot: 5_640_000,
    };
    expect(mergeCollectionDerived(existing, { catalogCursorSlot: 625_000 }).catalogCursorSlot).toBe(
      5_640_000,
    );
    expect(mergeCollectionDerived(existing, { catalogCursorSlot: 5_640_000 }).catalogCursorSlot).toBe(
      5_640_000,
    );
    expect(mergeCollectionDerived(existing, { catalogCursorSlot: 6_640_000 }).catalogCursorSlot).toBe(
      6_640_000,
    );
    expect(mergeCollectionDerived(existing, { floorLovelace: "2" }).catalogCursorSlot).toBe(5_640_000);
    expect(
      mergeCollectionDerived({ ...existing, catalogCursorSlot: undefined }, { catalogCursorSlot: 625_000 })
        .catalogCursorSlot,
    ).toBe(625_000);
  });

  it("strips indexer art leftovers on derived writes", () => {
    const policy = "ef".repeat(28);
    const next = mergeCollectionDerived(
      {
        policyId: policy,
        title: "X",
        description: "",
        logo: "/api/art/x?kind=logo",
        banner: "https://ipfs.io/ipfs/QmFloor",
        socials: {},
        ownerAddress: SERVICE_ADDRESS,
        floorLovelace: "1",
      },
      { floorLovelace: "2" },
    );
    expect(next.logo).toBe("");
    expect(next.banner).toBe("https://gateway.pinata.cloud/ipfs/QmFloor");
    expect(next.floorLovelace).toBe("2");
  });

  it("stores the latest mint as logo and banner until the owner sets media", () => {
    const policy = "ab".repeat(28);
    const rows = [
      { unit: `${policy}01`, image: "ipfs://older", createdAtSlot: 10 },
      { unit: `${policy}02`, image: "ipfs://newer", createdAtSlot: 40 },
    ];
    const open = {
      policyId: policy,
      title: "X",
      description: "",
      logo: "",
      banner: "",
      socials: {},
      ownerAddress: SERVICE_ADDRESS,
    };
    expect(derivedCollectionMedia(open, rows)).toEqual({
      logo: "https://gateway.pinata.cloud/ipfs/newer",
      banner: "https://gateway.pinata.cloud/ipfs/newer",
    });
    expect(
      derivedCollectionMedia(
        { ...open, logo: "https://gateway.pinata.cloud/ipfs/newer", banner: "https://gateway.pinata.cloud/ipfs/newer" },
        rows,
      ),
    ).toBeUndefined();
    expect(derivedCollectionMedia({ ...open, mediaOwnerSet: true, logo: "/media/logo" }, rows)).toBeUndefined();
    const locked = mergeCollectionDerived(
      { ...open, mediaOwnerSet: true, logo: "/media/logo", banner: "" },
      { logo: "https://cdn.example/mint.png", banner: "https://cdn.example/mint.png" },
    );
    expect(locked.logo).toBe("/media/logo");
    expect(locked.banner).toBe("");
    expect(locked.mediaOwnerSet).toBe(true);
    expect(derivedCollectionMedia({ ...open, logo: "/media/logo", banner: "" }, rows)).toBeUndefined();
  });
});

describe("collection titles from asset names", () => {
  const policy = "01ef3d1c".padEnd(56, "ab");

  it("uses the shared stem after the edition number", () => {
    expect(collectionTitleFromAssetNames(["Clay #1", "Clay #12", "Clay#3"], policy)).toBe("Clay");
    expect(assetNameStem("Cardano Kidz 3D #0008")).toBe("Cardano Kidz 3D");
    expect(assetNameStem("DeathQueensCardsS1#10")).toBe("DeathQueensCardsS1");
    expect(assetNameStem("OldsMobile Rocket 1949 #011")).toBe("OldsMobile Rocket 1949");
    expect(assetNameStem("MADinArt Story Comic - Page 1 #018")).toBe("MADinArt Story Comic - Page 1");
    expect(assetNameStem("0ldgranpas Garage #0003")).toBe("0ldgranpas Garage");
    expect(assetNameStem("Charli3 Cuties #0007")).toBe("Charli3 Cuties");
    expect(assetNameStem("MedicUkraine2022 #004 NFT")).toBe("MedicUkraine2022");
    expect(assetNameStem("MedicUkraine2022 #013 cNFT")).toBe("MedicUkraine2022");
    expect(assetNameStem("Monster Corp. [#0009]")).toBe("Monster Corp.");
    expect(assetNameStem("Dorian Nakamoto #10/32")).toBe("Dorian Nakamoto");
  });

  it("trims indexes and coordinates even when only one asset is named", () => {
    expect(collectionTitleFromAssetNames(["Attack on Vitalik 001.0850", ""], policy)).toBe(
      "Attack on Vitalik",
    );
    expect(collectionTitleFromAssetNames(["BabyAlien08122"], policy)).toBe("BabyAlien");
    expect(collectionTitleFromAssetNames(["CARDANOWHEELS001"], policy)).toBe("CARDANOWHEELS");
    expect(collectionTitleFromAssetNames(["Marina001"], policy)).toBe("Marina");
    expect(collectionTitleFromAssetNames(["NFTID001"], policy)).toBe("NFTID");
    expect(collectionTitleFromAssetNames(["TikiCabales_Scribble_0017", ""], policy)).toBe(
      "TikiCabales_Scribble",
    );
    expect(collectionTitleFromAssetNames(["HypeVoodoo_5"], policy)).toBe("HypeVoodoo");
    expect(collectionTitleFromAssetNames(["EK BADGE G-01"], policy)).toBe("EK BADGE G");
    expect(collectionTitleFromAssetNames(["Golden bull rider variant1"], policy)).toBe(
      "Golden bull rider",
    );
    expect(collectionTitleFromAssetNames(["#5 Brush World DANTE 6/10"], policy)).toBe(
      "Brush World DANTE",
    );
    for (const name of ["PAVIA -218 -178", "PAVIA -234 118", "PAVIA -33 32", "PAVIA 6 17", "PAVIA 70 13"]) {
      expect(collectionTitleFromAssetNames([name], policy)).toBe("PAVIA");
    }
  });

  it("keeps digits that belong to the shared name", () => {
    expect(assetNameStem("Guns N Roses M249")).toBe("Guns N Roses M249");
    expect(assetNameStem("D20")).toBe("D20");
    expect(assetNameStem("Cardano Potion 3")).toBe("Cardano Potion 3");
    expect(assetNameStem("FaceMare 8")).toBe("FaceMare 8");
    expect(assetNameStem("Golden Season 1")).toBe("Golden Season 1");
    expect(assetNameStem("My 9YO's Inspiration")).toBe("My 9YO's Inspiration");
    expect(assetNameStem("0010 Avengers Loki")).toBe("0010 Avengers Loki");
    expect(assetNameStem("010-Sneak Peek")).toBe("010-Sneak Peek");
  });

  it("falls back when named assets do not share a stem", () => {
    expect(collectionTitleFromAssetNames(["Banksy", "Batman"], policy)).toBe("Policy 01ef3d1c");
    expect(collectionTitleFromAssetNames(["Clay #1", ""], policy)).toBe("Clay");
    expect(collectionTitleFromAssetNames(["", ""], policy)).toBe("Policy 01ef3d1c");
    expect(collectionTitleFromAssetNames([], policy)).toBe("Policy 01ef3d1c");
  });

  it("ignores CIP-68 reference tokens and keeps an owner title", () => {
    const names = namesForCollectionTitle([
      { assetName: "000643b0" + "aa", name: "Reference" },
      { assetName: "000de140" + "aa", name: "Clay #1" },
      { assetName: "000de140" + "bb", name: "Clay #2" },
    ]);
    expect(names).toEqual(["Clay #1", "Clay #2"]);
    expect(derivedCollectionTitle({ policyId: policy, titleOwnerSet: true }, names)).toBeUndefined();
    expect(derivedCollectionTitle({ policyId: policy }, names)).toBe("Clay");
  });

  it("keeps titleOwnerSet once the owner saves settings", () => {
    const policyId = "cd".repeat(28);
    const existing = {
      policyId,
      chain: "cardano" as const,
      title: "Owner name",
      description: "",
      logo: "",
      banner: "",
      socials: {},
      ownerAddress: SERVICE_ADDRESS,
      titleOwnerSet: true,
    };
    const saved = mergeCollectionCms(existing, { ...existing, title: "Renamed", titleOwnerSet: true });
    expect(saved.title).toBe("Renamed");
    expect(saved.titleOwnerSet).toBe(true);
    const later = mergeCollectionCms(saved, { ...saved, title: saved.title, titleOwnerSet: undefined });
    expect(later.titleOwnerSet).toBe(true);
  });
});

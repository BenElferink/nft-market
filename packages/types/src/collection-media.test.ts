import { describe, expect, it } from "vitest";
import { CIP67_LABEL } from "./cip67.ts";
import {
  aggroStockPath,
  collectionMediaRef,
  collectionNeedsMintImage,
  collectionStockPath,
  isCollectionOwnerMedia,
  latestMintImageFromAssets,
  ownerCollectionMedia,
  resolveCollectionMedia,
  storedCollectionMedia,
} from "./collection-media.ts";

describe("collection media", () => {
  it("treats only /media uploads as owner-set", () => {
    expect(isCollectionOwnerMedia("/media/abc")).toBe(true);
    expect(isCollectionOwnerMedia("/api/art/policy?kind=logo")).toBe(false);
    expect(isCollectionOwnerMedia("https://ipfs.io/ipfs/Qm")).toBe(false);
    expect(isCollectionOwnerMedia("")).toBe(false);
    expect(ownerCollectionMedia("/api/art/x?kind=banner")).toBe("");
  });

  it("picks the latest mint with an image, not the first", () => {
    const policy = "ab".repeat(28);
    const image = latestMintImageFromAssets([
      { unit: `${policy}01`, image: "ipfs://first", createdAtSlot: 10, fetchedAt: 1 },
      { unit: `${policy}02`, image: "ipfs://latest", createdAtSlot: 90, fetchedAt: 2 },
      {
        unit: `${policy}${CIP67_LABEL.referenceNft}aa`,
        assetName: `${CIP67_LABEL.referenceNft}aa`,
        image: "ipfs://ref",
        createdAtSlot: 100,
        fetchedAt: 3,
      },
    ]);
    expect(image).toBe("https://gateway.pinata.cloud/ipfs/latest");
  });

  it("falls back to stock paths when owner media and mints are missing", () => {
    expect(collectionMediaRef("", "")).toBe("");
    expect(aggroStockPath("token")).toBe("/api/art/aggro-chain?kind=token");
    expect(resolveCollectionMedia({ logo: "", banner: "/api/art/x?kind=banner" }, "")).toEqual({
      logo: collectionStockPath("logo"),
      banner: collectionStockPath("banner"),
    });
    expect(resolveCollectionMedia({ logo: "https://cdn.example/a.png" }, "ipfs://mint")).toEqual({
      logo: "https://cdn.example/a.png",
      banner: "https://gateway.pinata.cloud/ipfs/mint",
    });
    expect(resolveCollectionMedia({ logo: "/media/logo" }, "ipfs://mint")).toEqual({
      logo: "/media/logo",
      banner: collectionStockPath("banner"),
    });
    expect(storedCollectionMedia("https://ipfs.io/ipfs/QmFloor")).toBe(
      "https://gateway.pinata.cloud/ipfs/QmFloor",
    );
    expect(storedCollectionMedia("/api/art/aggro-chain?kind=logo")).toBe("");
    expect(collectionMediaRef("https://cdn.example/logo.png", "ipfs://other")).toBe(
      "https://cdn.example/logo.png",
    );
    expect(collectionMediaRef("", "ipfs://mint", { mediaOwnerSet: true })).toBe("");
    expect(
      resolveCollectionMedia(
        { logo: "/media/logo", banner: "", mediaOwnerSet: true },
        "ipfs://mint",
      ),
    ).toEqual({
      logo: "/media/logo",
      banner: collectionStockPath("banner"),
    });
    expect(collectionNeedsMintImage({ logo: "", banner: "" })).toBe(true);
    expect(
      collectionNeedsMintImage({
        logo: "https://cdn.example/a.png",
        banner: "https://cdn.example/a.png",
      }),
    ).toBe(false);
    expect(collectionNeedsMintImage({ logo: "/media/logo", banner: "", mediaOwnerSet: true })).toBe(
      false,
    );
    expect(collectionNeedsMintImage({ logo: "/media/logo", banner: "" })).toBe(false);
  });
});

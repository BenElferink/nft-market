import { describe, expect, it } from "vitest";
import type { CollectionRecord } from "@aggro/types";
import { collectionArt, collectionMintUnit, collectionOgImage } from "./collection-art";
import { mediaSrc } from "./art";

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const P = "https://gateway.pinata.cloud/ipfs/";
const base = { policyId: "a".repeat(56), title: "Art", logo: "", banner: "", latestMintImage: "ipfs://QmHash" } as CollectionRecord;
describe("collection artwork", () => {
  it("uses the initial known mint image without a lookup", () => {
    // IPFS media has no unit-less source: stock art, never an /ipfs/{cid} URL.
    expect(collectionArt(base)).toEqual({ logo: "/art/logo.svg", banner: "/art/banner.svg" });
  });
  it("preserves owner artwork and shows stock art for an IPFS mint preview without a unit", () => {
    expect(collectionArt({ ...base, logo: "https://cdn.example/logo.png" }, "ipfs://Different")).toEqual({ logo: "https://cdn.example/logo.png", banner: "/art/banner.svg" });
    expect(collectionArt({ ...base, logo: "https://cdn.example/logo.png" }, "https://cdn.example/m.png")).toEqual({ logo: "https://cdn.example/logo.png", banner: "https://cdn.example/m.png" });
  });
  it("does not replace owner-locked empty fields with mint artwork", () => {
    expect(collectionArt({ ...base, mediaOwnerSet: true })).toEqual({ logo: "", banner: "" });
  });

  describe("latest mint unit through the API asset route", () => {
    const unit = `${"a".repeat(56)}000de14001`;
    const api = (variant: string) => `https://api.aggro.pro/ipfs/asset/${unit}/${variant}`;
    const withUnit = { ...base, latestMintUnit: unit } as CollectionRecord;

    it("serves derived logo as thumb512 and banner as large", () => {
      expect(collectionArt(withUnit)).toEqual({ logo: api("thumb512"), banner: api("large") });
      // Stored derived URLs (the legacy gateway image) are replaced too.
      expect(collectionArt({ ...withUnit, logo: "https://gateway.pinata.cloud/ipfs/QmHash", banner: "https://gateway.pinata.cloud/ipfs/QmHash" })).toEqual({ logo: api("thumb512"), banner: api("large") });
      expect(collectionMintUnit(withUnit)).toBe(unit);
    });
    it("keeps the unchanged path without a unit", () => {
      expect(collectionArt(base)).toEqual({ logo: "/art/logo.svg", banner: "/art/banner.svg" });
      expect(collectionMintUnit(base)).toBeUndefined();
    });
    it.each(["", "  ", "not-hex!", "abc123", "A".repeat(200)])("ignores the invalid unit %j", (bad) => {
      const record = { ...base, latestMintUnit: bad } as CollectionRecord;
      expect(collectionMintUnit(record)).toBeUndefined();
      expect(collectionArt(record)).toEqual({ logo: "/art/logo.svg", banner: "/art/banner.svg" });
    });
    it("never routes owner uploads through the asset route", () => {
      const owner = { ...withUnit, logo: "https://api.aggro.pro/media/" + "a".repeat(32), banner: "" } as CollectionRecord;
      expect(collectionMintUnit(owner)).toBeUndefined();
      expect(collectionArt(owner)).toEqual({ logo: owner.logo, banner: "" });
      expect(collectionArt({ ...withUnit, mediaOwnerSet: true, logo: "", banner: "" } as CollectionRecord)).toEqual({ logo: "", banner: "" });
    });
    it("keeps on-chain, relative and non-image latest mints off the asset route", () => {
      for (const image of ["data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=", "/art/token.svg", "https://cdn.example/clip.mp4", "https://cdn.example/model.glb"]) {
        const record = { ...withUnit, latestMintImage: image } as CollectionRecord;
        expect(collectionMintUnit(record)).toBeUndefined();
        expect(collectionArt(record).logo).not.toContain("/ipfs/asset/");
        expect(collectionOgImage(record, image)).not.toContain("/ipfs/asset/");
      }
      // The explicit latest-mint argument decides when the record has none.
      expect(collectionMintUnit({ ...withUnit, latestMintImage: "" } as CollectionRecord, "data:image/svg+xml;base64,AA==")).toBeUndefined();
      expect(collectionMintUnit({ ...withUnit, latestMintImage: "" } as CollectionRecord)).toBeUndefined();
      expect(collectionMintUnit({ ...withUnit, latestMintImage: "" } as CollectionRecord, "ipfs://QmOther")).toBe(unit);
    });
    it("requires the unit to belong to the collection policy, case-insensitively", () => {
      const other = `${"b".repeat(56)}000de14001`;
      expect(collectionMintUnit({ ...base, latestMintUnit: other } as CollectionRecord)).toBeUndefined();
      expect(collectionArt({ ...base, latestMintUnit: other } as CollectionRecord).logo).toBe("/art/logo.svg");
      expect(collectionMintUnit({ ...base, policyId: "A".repeat(56), latestMintUnit: unit } as CollectionRecord)).toBe(unit);
      expect(collectionMintUnit({ ...base, latestMintUnit: unit.toUpperCase() } as CollectionRecord)).toBe(unit.toUpperCase());
    });
    it("an explicit mint unit takes precedence and serves derived art", () => {
      expect(collectionArt(base, "ipfs://QmHash", unit)).toEqual({ logo: api("thumb512"), banner: api("large") });
      expect(collectionOgImage(base, "ipfs://QmHash", unit)).toBe(api("thumb512"));
    });
    it("loads a stored IPFS logo or banner by its own in-policy unit, else stock art", () => {
      const stored = { ...base, mediaOwnerSet: true, logo: `ipfs://${cid}/l.png`, banner: `ipfs://${cid}/b.png`, logoUnit: unit, bannerUnit: unit } as CollectionRecord;
      expect(collectionArt(stored)).toEqual({ logo: api("thumb512"), banner: api("large") });
      expect(collectionOgImage(stored)).toBe(api("thumb512"));
      const foreign = { ...stored, logoUnit: `${"b".repeat(56)}00`, bannerUnit: "" } as CollectionRecord;
      expect(collectionArt(foreign)).toEqual({ logo: "/art/logo.svg", banner: "/art/banner.svg" });
      expect(collectionOgImage(foreign)).toBe("/art/banner.svg");
    });
    it("passes the API url through the media source resolver unchanged", () => {
      expect(mediaSrc(api("thumb512"), "seed", "logo")).toBe(api("thumb512"));
    });
    it("loads stored IPFS art by its own unit when the latest mint has none", () => {
      const logoUnit = `${"a".repeat(56)}000de14002`, bannerUnit = `${"a".repeat(56)}000de14003`;
      const stored = { ...base, logo: `ipfs://${cid}`, banner: `${P}${cid}`, logoUnit, bannerUnit } as CollectionRecord;
      expect(collectionArt(stored)).toEqual({
        logo: `https://api.aggro.pro/ipfs/asset/${logoUnit}/thumb512`,
        banner: `https://api.aggro.pro/ipfs/asset/${bannerUnit}/large`,
      });
      // Owner-locked IPFS art keeps its own unit; the latest-mint unit still wins when derived.
      expect(collectionArt({ ...stored, mediaOwnerSet: true } as CollectionRecord).banner).toBe(`https://api.aggro.pro/ipfs/asset/${bannerUnit}/large`);
      expect(collectionArt({ ...stored, latestMintUnit: unit } as CollectionRecord)).toEqual({ logo: api("thumb512"), banner: api("large") });
    });
    it("shows stock art for IPFS art without a usable unit", () => {
      const other = `${"b".repeat(56)}000de14002`;
      for (const record of [
        { ...base, logo: `ipfs://${cid}`, banner: `ipfs://${cid}` },
        { ...base, logo: `ipfs://${cid}`, banner: `ipfs://${cid}`, logoUnit: other, bannerUnit: "not-hex" },
      ] as CollectionRecord[]) expect(collectionArt(record)).toEqual({ logo: "/art/logo.svg", banner: "/art/banner.svg" });
      // A unit names the stored art only: https art, an owner upload and mint-derived fallbacks keep their path.
      const owner = "https://api.aggro.pro/media/" + "c".repeat(32);
      expect(collectionArt({ ...base, logo: "https://cdn.example/logo.png", banner: owner, logoUnit: unit, bannerUnit: unit } as CollectionRecord)).toEqual({ logo: "https://cdn.example/logo.png", banner: owner });
      expect(collectionArt({ ...base, logoUnit: unit, bannerUnit: unit } as CollectionRecord)).toEqual({ logo: "/art/logo.svg", banner: "/art/banner.svg" });
    });
    it("uses the absolute thumb512 URL for OG images only when derived", () => {
      expect(collectionOgImage(withUnit)).toBe(api("thumb512"));
      // A crawler never gets an ipfs:// reference, a gateway URL or an /ipfs/{cid} URL.
      expect(collectionOgImage(base, `ipfs://${cid}/a.png`)).toBe("/art/banner.svg");
      expect(collectionOgImage(base, `${P}${cid}`)).toBe("/art/banner.svg");
      expect(collectionOgImage(base, "https://cdn.example/m.png")).toBe("https://cdn.example/m.png");
      expect(collectionOgImage(base, "ipfs://QmHash")).toBe("/art/banner.svg");
      expect(collectionOgImage(base)).toBe("/art/banner.svg");
      const owner = { ...withUnit, mediaOwnerSet: true, banner: "https://api.aggro.pro/media/" + "b".repeat(32) } as CollectionRecord;
      expect(collectionOgImage(owner)).toBe(owner.banner);
    });
  });
});

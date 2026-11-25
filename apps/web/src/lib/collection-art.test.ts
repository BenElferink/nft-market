import { describe, expect, it } from "vitest";
import type { CollectionRecord } from "@aggro/types";
import { collectionArt, collectionMintUnit, collectionOgImage } from "./collection-art";
import { mediaSrc } from "./art";

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const P = "https://gateway.pinata.cloud/ipfs/";
const base = { policyId: "a".repeat(56), title: "Art", logo: "", banner: "", latestMintImage: "ipfs://QmHash" } as CollectionRecord;
describe("collection artwork", () => {
  it("uses the initial known mint image without a lookup", () => {
    expect(collectionArt(base)).toEqual({ logo: "ipfs://QmHash", banner: "ipfs://QmHash" });
  });
  it("preserves owner artwork and uses an explicit mint preview for missing fields", () => {
    expect(collectionArt({ ...base, logo: "https://cdn.example/logo.png" }, "ipfs://Different")).toEqual({ logo: "https://cdn.example/logo.png", banner: "ipfs://Different" });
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
      expect(collectionArt(base)).toEqual({ logo: "ipfs://QmHash", banner: "ipfs://QmHash" });
      expect(collectionMintUnit(base)).toBeUndefined();
    });
    it.each(["", "  ", "not-hex!", "abc123", "A".repeat(200)])("ignores the invalid unit %j", (bad) => {
      const record = { ...base, latestMintUnit: bad } as CollectionRecord;
      expect(collectionMintUnit(record)).toBeUndefined();
      expect(collectionArt(record)).toEqual({ logo: "ipfs://QmHash", banner: "ipfs://QmHash" });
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
      expect(collectionArt({ ...base, latestMintUnit: other } as CollectionRecord).logo).toBe("ipfs://QmHash");
      expect(collectionMintUnit({ ...base, policyId: "A".repeat(56), latestMintUnit: unit } as CollectionRecord)).toBe(unit);
      expect(collectionMintUnit({ ...base, latestMintUnit: unit.toUpperCase() } as CollectionRecord)).toBe(unit.toUpperCase());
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
    it("keeps the stored or derived value when stored art has no usable unit", () => {
      const other = `${"b".repeat(56)}000de14002`;
      for (const record of [
        { ...base, logo: `ipfs://${cid}`, banner: `ipfs://${cid}` },
        { ...base, logo: `ipfs://${cid}`, banner: `ipfs://${cid}`, logoUnit: other, bannerUnit: "not-hex" },
      ] as CollectionRecord[]) expect(collectionArt(record)).toEqual({ logo: `ipfs://${cid}`, banner: `ipfs://${cid}` });
      // A unit names the stored art only: https art, an owner upload and mint-derived fallbacks keep their path.
      const owner = "https://api.aggro.pro/media/" + "c".repeat(32);
      expect(collectionArt({ ...base, logo: "https://cdn.example/logo.png", banner: owner, logoUnit: unit, bannerUnit: unit } as CollectionRecord)).toEqual({ logo: "https://cdn.example/logo.png", banner: owner });
      expect(collectionArt({ ...base, logoUnit: unit, bannerUnit: unit } as CollectionRecord)).toEqual({ logo: "ipfs://QmHash", banner: "ipfs://QmHash" });
    });
    it("uses the absolute thumb512 URL for OG images only when derived", () => {
      expect(collectionOgImage(withUnit)).toBe(api("thumb512"));
      // A crawler gets the API URL, never an ipfs:// reference or a gateway URL.
      expect(collectionOgImage(base, `ipfs://${cid}/a.png`)).toBe(`https://api.aggro.pro/ipfs/${cid}/a.png`);
      expect(collectionOgImage(base, `${P}${cid}`)).toBe(`https://api.aggro.pro/ipfs/${cid}`);
      expect(collectionOgImage(base, "ipfs://QmHash")).toBe("/art/banner.svg");
      expect(collectionOgImage(base)).toBe("/art/banner.svg");
      const owner = { ...withUnit, mediaOwnerSet: true, banner: "https://api.aggro.pro/media/" + "b".repeat(32) } as CollectionRecord;
      expect(collectionOgImage(owner)).toBe(owner.banner);
    });
  });
});

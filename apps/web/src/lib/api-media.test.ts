import { afterEach, describe, expect, it, vi } from "vitest";
import { apiFileUrl, apiMediaCardSources, apiMediaUrl, assetOgImages, isAssetUnit } from "./api-media";

const unit = "a".repeat(56) + "48656c64";

describe("apiMediaUrl", () => {
  afterEach(() => vi.unstubAllEnvs());

  it("derives asset routes from the API origin", () => {
    vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.example.test/v1/");
    expect(apiMediaUrl(unit, "thumb256")).toBe(`https://api.example.test/ipfs/asset/${unit}/thumb256`);
    expect(apiMediaUrl(unit.toUpperCase(), "large")).toBe(`https://api.example.test/ipfs/asset/${unit}/large`);
    expect(apiMediaUrl(unit, "original")).toMatch(/\/original$/);
  });

  it("defaults to the production API and builds card candidates", () => {
    vi.stubEnv("NEXT_PUBLIC_API_URL", undefined);
    const { src, srcSet } = apiMediaCardSources(unit);
    expect(src).toBe(`https://api.aggro.pro/ipfs/asset/${unit}/thumb256`);
    expect(srcSet).toBe(`${src} 256w, https://api.aggro.pro/ipfs/asset/${unit}/thumb512 512w`);
  });

  it("accepts only hex units", () => {
    expect(isAssetUnit(unit)).toBe(true);
    expect(isAssetUnit(undefined)).toBe(false);
    expect(isAssetUnit("not-a-unit")).toBe(false);
    expect(isAssetUnit("ab")).toBe(false);
  });
});

describe("apiFileUrl", () => {
  afterEach(() => vi.unstubAllEnvs());

  it("builds the bare file URL and the HTML directory URL on the API origin", () => {
    vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.example.test/v1/");
    expect(apiFileUrl(unit, 2)).toBe(`https://api.example.test/ipfs/asset/${unit}/files/2`);
    expect(apiFileUrl(unit.toUpperCase(), 0, true)).toBe(`https://api.example.test/ipfs/asset/${unit}/files/0/`);
  });

  it("rejects an index the route cannot address", () => {
    for (const index of [-1, 256, 1.5, Number.NaN]) expect(() => apiFileUrl(unit, index)).toThrow(RangeError);
  });
});

describe("assetOgImages", () => {
  it("uses the absolute thumb512 URL when the asset has a unit and image", () => {
    vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.example.test");
    expect(assetOgImages({ image: "ipfs://Qm", asset: { unit } })).toEqual([`https://api.example.test/ipfs/asset/${unit}/thumb512`]);
    vi.unstubAllEnvs();
  });
  it("keeps the raw image without a unit and omits images when absent", () => {
    expect(assetOgImages({ image: "https://cdn.example/a.png", asset: { unit: "" } })).toEqual(["https://cdn.example/a.png"]);
    // ipfs:// is not crawler-fetchable: valid references use the API URL, invalid ones are dropped.
    const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
    vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.example.test");
    expect(assetOgImages({ image: `ipfs://${cid}/a.png`, asset: { unit: "" } })).toEqual([`https://api.example.test/ipfs/${cid}/a.png`]);
    vi.unstubAllEnvs();
    expect(assetOgImages({ image: "ipfs://Qm", asset: { unit: "" } })).toBeUndefined();
    // An old-form gateway image never reaches a crawler either.
    vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.example.test");
    expect(assetOgImages({ image: `https://gateway.pinata.cloud/ipfs/${cid}/a.png`, asset: { unit: "" } })).toEqual([`https://api.example.test/ipfs/${cid}/a.png`]);
    vi.unstubAllEnvs();
    expect(assetOgImages({ asset: { unit } })).toBeUndefined();
  });
});

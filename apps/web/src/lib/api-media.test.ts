import { afterEach, describe, expect, it, vi } from "vitest";
import { apiMediaCardSources, apiMediaUrl, assetOgImages, isAssetUnit } from "./api-media";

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

describe("assetOgImages", () => {
  it("uses the absolute thumb512 URL when the asset has a unit and image", () => {
    vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.example.test");
    expect(assetOgImages({ image: "ipfs://Qm", asset: { unit } })).toEqual([`https://api.example.test/ipfs/asset/${unit}/thumb512`]);
    vi.unstubAllEnvs();
  });
  it("keeps the raw image without a unit and omits images when absent", () => {
    expect(assetOgImages({ image: "ipfs://Qm", asset: { unit: "" } })).toEqual(["ipfs://Qm"]);
    expect(assetOgImages({ asset: { unit } })).toBeUndefined();
  });
});

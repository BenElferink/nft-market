import { describe, expect, it } from "vitest";
import { AGGRO_STOCK_SEED } from "@aggro/types";
import { artPath, mediaSrc, renderArtSvg } from "./art";

describe("stock art", () => {
  it("uses one transparent neutral placeholder for every asset seed", () => {
    const svg = renderArtSvg("alpha-unit", "token");
    expect(svg).toContain("<svg");
    expect(svg).toContain('aria-label="No image available"');
    expect(svg).toContain('stroke="#727984"');
    expect(svg).not.toContain("<rect");
    expect(renderArtSvg("alpha-unit", "token")).toBe(svg);
    expect(renderArtSvg("bravo-unit", "token")).toBe(svg);
    expect(artPath("alpha-unit")).toBe(`/api/art/${AGGRO_STOCK_SEED}?kind=token`);
    expect(artPath("other", "token")).toBe(`/api/art/${AGGRO_STOCK_SEED}?kind=token`);
  });

  it("keeps real media urls and folds generated art into stock", () => {
    expect(mediaSrc("/api/art/abc?kind=token", "abc")).toBe(`/api/art/${AGGRO_STOCK_SEED}?kind=token`);
    expect(mediaSrc("/api/art/abc?kind=banner", "abc")).toBe(`/api/art/${AGGRO_STOCK_SEED}?kind=banner`);
    expect(mediaSrc("/api/art/abc?kind=logo", "abc", "token")).toBe(`/api/art/${AGGRO_STOCK_SEED}?kind=logo`);
    expect(mediaSrc("/demo/clip.webm", "abc")).toBe("/demo/clip.webm");
    expect(mediaSrc("ipfs://QmHash", "abc")).toBe("https://gateway.pinata.cloud/ipfs/QmHash");
    expect(mediaSrc(undefined, "seed")).toBe(`/api/art/${AGGRO_STOCK_SEED}?kind=token`);
    expect(mediaSrc(undefined, "seed", "banner")).toBe(`/api/art/${AGGRO_STOCK_SEED}?kind=banner`);
    expect(mediaSrc(undefined, "seed", "logo")).toBe(`/api/art/${AGGRO_STOCK_SEED}?kind=logo`);
  });

  it("uses the same neutral stock placeholder for collection media", () => {
    const logo = renderArtSvg("policy-a", "logo");
    expect(logo).toBe(renderArtSvg("policy-b", "logo"));
    expect(logo).toContain('aria-label="No image available"');
    expect(logo).toContain('stroke="#727984"');
    expect(logo).not.toContain("<rect");
    expect(renderArtSvg("policy-a", "banner")).toBe(renderArtSvg("other", "banner"));
    expect(logo).toContain("<circle");
    expect(logo).toContain("<path");
  });
});

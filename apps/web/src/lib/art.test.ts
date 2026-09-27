import { describe, expect, it } from "vitest";
import { mediaSrc, renderArtSvg } from "./art";

describe("generative art", () => {
  it("renders a unique svg for a seed", () => {
    const svg = renderArtSvg("alpha-unit", "token");
    expect(svg).toContain("<svg");
    expect(svg.length).toBeGreaterThan(400);
    expect(renderArtSvg("alpha-unit", "token")).toBe(svg);
    expect(renderArtSvg("bravo-unit", "token")).not.toBe(svg);
  });

  it("keeps remote and generated media urls", () => {
    expect(mediaSrc("/api/art/abc?kind=token", "abc")).toBe("/api/art/abc?kind=token");
    expect(mediaSrc("/demo/clip.webm", "abc")).toBe("/demo/clip.webm");
    expect(mediaSrc("ipfs://QmHash", "abc")).toBe("https://ipfs.io/ipfs/QmHash");
    expect(mediaSrc(undefined, "seed", "banner")).toBe("/api/art/aggro-stock?kind=banner");
    expect(mediaSrc(undefined, "seed", "logo")).toBe("/api/art/aggro-stock?kind=logo");
  });

  it("locks collection placeholders to one purple Aggro stock image", () => {
    const logo = renderArtSvg("policy-a", "logo");
    expect(logo).toBe(renderArtSvg("policy-b", "logo"));
    expect(logo).toContain("#6d4aff");
    expect(logo).toContain("AGGRO");
    expect(renderArtSvg("policy-a", "banner")).toBe(renderArtSvg("other", "banner"));
  });
});

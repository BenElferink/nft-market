import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { artPath, mediaSrc, thumbnailSrc } from "./art";
import { imageConfigDefault } from "next/dist/shared/lib/image-config";
import nextConfig from "../../next.config";

const renderArtSvg = (_seed: string, kind: string) => readFileSync(`apps/web/public/art/${kind}.svg`, "utf8");

describe("stock art", () => {
  it("requests only configured Next optimizer widths and qualities", () => {
    const url = new URL(thumbnailSrc("https://gateway.pinata.cloud/ipfs/test"), "https://aggro.pro");
    const images = { ...imageConfigDefault, ...nextConfig.images };
    expect([...images.deviceSizes, ...images.imageSizes]).toContain(Number(url.searchParams.get("w")));
    expect(images.qualities).toContain(Number(url.searchParams.get("q")));
  });
  it("uses one transparent neutral placeholder for every asset seed", () => {
    const svg = renderArtSvg("alpha-unit", "token");
    expect(svg).toContain("<svg");
    expect(svg).toContain('aria-label="No image available"');
    expect(svg).toContain('stroke="#727984"');
    expect(svg).not.toContain("<rect");
    expect(renderArtSvg("alpha-unit", "token")).toBe(svg);
    expect(renderArtSvg("bravo-unit", "token")).toBe(svg);
    expect(artPath("alpha-unit")).toBe("/art/token.svg");
    expect(artPath("other", "token")).toBe("/art/token.svg");
  });

  it("keeps real media urls and folds generated art into stock", () => {
    expect(mediaSrc("/api/art/abc?kind=token", "abc")).toBe("/art/token.svg");
    expect(mediaSrc("/api/art/abc?kind=banner", "abc")).toBe("/art/banner.svg");
    expect(mediaSrc("/api/art/abc?kind=logo", "abc", "token")).toBe("/art/logo.svg");
    expect(mediaSrc("/demo/clip.webm", "abc")).toBe("/demo/clip.webm");
    expect(mediaSrc("ipfs://QmHash", "abc")).toBe("https://gateway.pinata.cloud/ipfs/QmHash");
    expect(mediaSrc(undefined, "seed")).toBe("/art/token.svg");
    expect(mediaSrc(undefined, "seed", "banner")).toBe("/art/banner.svg");
    expect(mediaSrc(undefined, "seed", "logo")).toBe("/art/logo.svg");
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

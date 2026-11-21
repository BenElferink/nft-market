import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { artPath, mediaSrc } from "./art";
import nextConfig from "../../next.config";
import { LEGACY_IPFS_GATEWAY } from "@aggro/types";

const renderArtSvg = (_seed: string, kind: string) => readFileSync(`apps/web/public/art/${kind}.svg`, "utf8");

describe("stock art", () => {
  it("uses stock artwork for rejected retired gateway URLs", () => {
    const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
    for (const source of [`${LEGACY_IPFS_GATEWAY}${cid}/../art.png`, `${LEGACY_IPFS_GATEWAY}invalid`]) {
      expect(mediaSrc(source, "asset")).toBe("/art/token.svg");
      expect(mediaSrc(source, "collection", "logo")).toBe("/art/logo.svg");
    }
  });
  it("disables arbitrary-CID server optimization while preserving direct media", () => {
    expect(nextConfig.images?.unoptimized).toBe(true);
    // An invalid ipfs:// reference has no fetchable form and never becomes a gateway URL.
    expect(mediaSrc("ipfs://test", "test")).toBe("/art/token.svg");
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
    expect(mediaSrc("ipfs://QmHash", "abc")).toBe("/art/token.svg");
    const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
    for (const stored of [`ipfs://${cid}/a.png?filename=a.png`, `https://gateway.pinata.cloud/ipfs/${cid}/a.png?filename=a.png`]) {
      expect(mediaSrc(stored, "abc")).toBe("/art/token.svg");
    }
    // NFT-408 leftovers: an unparseable gateway URL and a spaced filename are stock art too.
    for (const stored of ["https://gateway.pinata.cloud/ipfs/invalid", `https://gateway.pinata.cloud/ipfs/${cid}/../a.png`, `ipfs://${cid}/a.png?filename=a b`, "ipfs://QmHash"]) {
      expect(mediaSrc(stored, "abc"), stored).toBe("/art/token.svg");
    }
    expect(mediaSrc("ar://abc", "abc")).toMatch(/^https:\/\/.*abc/);
    expect(mediaSrc("https://cdn.example/a.png", "abc")).toBe("https://cdn.example/a.png");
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

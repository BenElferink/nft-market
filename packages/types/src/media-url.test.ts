import { describe, expect, it } from "vitest";
import { joinMetadataText, rewriteMediaUrl } from "./media-url.ts";

describe("rewriteMediaUrl", () => {
  it("joins CIP-25 chunks and maps ipfs/arweave onto https gateways", () => {
    expect(joinMetadataText(["ipfs://", "QmHash"])).toBe("ipfs://QmHash");
    expect(rewriteMediaUrl("ipfs://QmHash")).toBe("https://gateway.pinata.cloud/ipfs/QmHash");
    expect(rewriteMediaUrl("ipfs://ipfs/QmHash")).toBe("https://gateway.pinata.cloud/ipfs/QmHash");
    expect(rewriteMediaUrl("https://ipfs.io/ipfs/QmHash")).toBe("https://gateway.pinata.cloud/ipfs/QmHash");
    expect(rewriteMediaUrl("ar://abc")).toBe("https://arweave.net/abc");
    expect(rewriteMediaUrl("https://cdn.example/a.png")).toBe("https://cdn.example/a.png");
    expect(rewriteMediaUrl("/api/art/x")).toBe("/api/art/x");
  });
});

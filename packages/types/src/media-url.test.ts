import { describe, expect, it } from "vitest";
import { joinMetadataText, rewriteMediaUrl } from "./media-url.ts";
import { LEGACY_IPFS_GATEWAY, PUBLIC_IPFS_GATEWAY } from "./ipfs";

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";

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
  it("normalizes the exact dedicated gateway to public while retaining encoded content", () => {
    expect(rewriteMediaUrl(`${LEGACY_IPFS_GATEWAY}${cid}/a%20b.png?filename=a%20b.png`)).toBe(`${PUBLIC_IPFS_GATEWAY}${cid}/a%20b.png?filename=a%20b.png`);
    const other = `https://unrelated.mypinata.cloud/ipfs/${cid}`;
    expect(rewriteMediaUrl(other)).toBe(other);
  });
  it("discards unsafe retired gateway URLs so they cannot be requested directly", () => {
    const host = new URL(LEGACY_IPFS_GATEWAY).origin;
    for (const source of [`${host}:443/ipfs/${cid}`, `${host}:8443/ipfs/${cid}`, `${host}/prefix/ipfs/${cid}`, `${LEGACY_IPFS_GATEWAY}${cid}#fragment`, `${LEGACY_IPFS_GATEWAY}${cid}/a/../file.png`, `${LEGACY_IPFS_GATEWAY}${cid}/%252e%252e/file.png`]) {
      expect(rewriteMediaUrl(source), source).toBe("");
    }
  });
});

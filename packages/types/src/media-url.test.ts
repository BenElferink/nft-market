import { describe, expect, it } from "vitest";
import { canonicalMediaRef, joinMetadataText, rewriteMediaUrl, sameMediaRef } from "./media-url.ts";
import { LEGACY_IPFS_GATEWAY, PUBLIC_IPFS_GATEWAY } from "./ipfs";

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";

describe("rewriteMediaUrl", () => {
  it("joins CIP-25 chunks and stores ipfs as content references and maps arweave onto https", () => {
    expect(joinMetadataText(["ipfs://", "QmHash"])).toBe("ipfs://QmHash");
    expect(rewriteMediaUrl("ipfs://QmHash")).toBe("ipfs://QmHash");
    expect(rewriteMediaUrl("ipfs://ipfs/QmHash")).toBe("ipfs://QmHash");
    expect(rewriteMediaUrl("https://ipfs.io/ipfs/QmHash")).toBe("ipfs://QmHash");
    expect(rewriteMediaUrl("https://gateway.pinata.cloud/ipfs/QmHash")).toBe("ipfs://QmHash");
    expect(rewriteMediaUrl(cid)).toBe(`ipfs://${cid}`);
    expect(rewriteMediaUrl(`ipfs://${cid}/image.png?filename=x.png`)).toBe(`ipfs://${cid}/image.png?filename=x.png`);
    expect(rewriteMediaUrl("ar://abc")).toBe("https://arweave.net/abc");
    expect(rewriteMediaUrl("https://cdn.example/a.png")).toBe("https://cdn.example/a.png");
    expect(rewriteMediaUrl("/api/art/x")).toBe("/api/art/x");
  });
  it("normalizes the exact dedicated gateway to a content reference while retaining encoded content", () => {
    expect(rewriteMediaUrl(`${LEGACY_IPFS_GATEWAY}${cid}/a%20b.png?filename=a%20b.png`)).toBe(`ipfs://${cid}/a%20b.png?filename=a%20b.png`);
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

describe("stored IPFS forms", () => {
  it("never turns an ipfs:// reference back into a gateway URL", () => {
    for (const source of [`ipfs://${cid}`, `ipfs://ipfs/${cid}/a.png`, `${PUBLIC_IPFS_GATEWAY}${cid}`, cid]) {
      expect(rewriteMediaUrl(source)).toMatch(/^ipfs:\/\//);
      expect(rewriteMediaUrl(rewriteMediaUrl(source))).toBe(rewriteMediaUrl(source));
    }
  });
  it("compares old gateway strings and new references as the same media", () => {
    const old = `${PUBLIC_IPFS_GATEWAY}${cid}/a%20b.png?filename=a.png`;
    const ref = `ipfs://${cid}/a%20b.png?filename=a.png`;
    expect(canonicalMediaRef(old)).toBe(ref);
    expect(sameMediaRef(old, ref)).toBe(true);
    expect(sameMediaRef(ref, old)).toBe(true);
    expect(sameMediaRef(old, `ipfs://${cid}/other.png`)).toBe(false);
    expect(sameMediaRef(ref, undefined)).toBe(false);
    expect(sameMediaRef("https://cdn.example/a.png", "https://cdn.example/a.png")).toBe(true);
    expect(sameMediaRef("https://cdn.example/a.png", "https://cdn.example/b.png")).toBe(false);
    const rejected = `${LEGACY_IPFS_GATEWAY}${cid}#fragment`;
    expect(canonicalMediaRef(rejected)).toBe(rejected);
  });
  it("converts legacy rows by a lossless prefix swap and compares by decoded key", () => {
    for (const tail of ["/a b.mp3", "/ártwork.mp3", "/a (1).mp3", "/a#b.mp3", "/a%zz.mp3", "/a%20b.mp3", "/a%C3%A1.mp3?filename=a b.mp3", ""]) {
      expect(canonicalMediaRef(`${PUBLIC_IPFS_GATEWAY}${cid}${tail}`)).toBe(`ipfs://${cid}${tail}`);
      expect(sameMediaRef(`${PUBLIC_IPFS_GATEWAY}${cid}${tail}`, `ipfs://${cid}${tail}`)).toBe(true);
    }
    for (const [a, b] of [
      [`ipfs://${cid}/a b.mp3`, `ipfs://${cid}/a%20b.mp3`],
      [`${PUBLIC_IPFS_GATEWAY}${cid}/a (1).mp3`, `ipfs://${cid}/a%20(1).mp3`],
      [`${PUBLIC_IPFS_GATEWAY}${cid}/a (1).mp3`, `ipfs://${cid}/a%20%281%29.mp3`],
      [`ipfs://${cid}/ártwork.mp3`, `ipfs://${cid}/%C3%A1rtwork.mp3`],
      [`ipfs://${cid}/a%2fb`, `ipfs://${cid}/a%2Fb`],
    ] as const) expect(sameMediaRef(a, b), `${a} ${b}`).toBe(true);
    for (const [a, b] of [
      [`ipfs://${cid}/a#b.mp3`, `ipfs://${cid}/a.mp3`],
      [`ipfs://${cid}/a%zz.mp3`, `ipfs://${cid}/a.mp3`],
      [`ipfs://${cid}/a.mp3?filename=x`, `ipfs://${cid}/a.mp3`],
      [`ipfs://${cid}/a%25zz`, `ipfs://${cid}/a%zz2`],
    ] as const) expect(sameMediaRef(a, b), `${a} ${b}`).toBe(false);
  });
});

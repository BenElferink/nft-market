import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { DEFAULT_IPFS_GATEWAYS, DEDICATED_IPFS_GATEWAY, PUBLIC_IPFS_GATEWAY, ipfsGatewayUrl, isValidIpfsCid, parseIpfsReference, validIpfsGateway, validateIpfsPath } from "./ipfs";

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const v1 = "bafybeib4trbt4hllidmbfdejktimmwczhvcuskzkdh23zigd5x5b4zohm4";

describe("IPFS content identity", () => {
  it("uses private then public upstream delivery and recognizes only the exact dedicated host", () => {
    expect(DEFAULT_IPFS_GATEWAYS).toEqual([DEDICATED_IPFS_GATEWAY, PUBLIC_IPFS_GATEWAY]);
    expect(parseIpfsReference(`${DEDICATED_IPFS_GATEWAY}${cid}/art%20one.png`)).toEqual({ cid, path: "/art%20one.png" });
    expect(ipfsGatewayUrl({ cid, path: "" })).toBe(`${DEDICATED_IPFS_GATEWAY}${cid}`);
    expect(parseIpfsReference(`https://unrelated.mypinata.cloud/ipfs/${cid}`)).toBeNull();
    expect(parseIpfsReference(`https://moccasin-impressive-constrictor-229.mypinata.cloud.evil.example/ipfs/${cid}`)).toBeNull();
  });
  it("matches the Go parser corpus", () => {
    const cases = JSON.parse(readFileSync("backend/testdata/parity/media-delivery.json", "utf8")) as { source: string; cid?: string; path?: string }[];
    for (const item of cases) expect(parseIpfsReference(item.source), item.source).toEqual(item.cid ? { cid: item.cid, path: item.path ?? "" } : null);
  });
  it("accepts valid CID versions and rejects malformed multihashes", () => {
    expect(isValidIpfsCid(cid)).toBe(true);
    expect(isValidIpfsCid(v1)).toBe(true);
    for (const bad of ["QmHash", "bafybogus", "b" + "a".repeat(58), v1.toUpperCase(), "zbad", ""]) expect(isValidIpfsCid(bad)).toBe(false);
  });
  it("recovers the same reference from metadata, old gateways and subdomains", () => {
    for (const source of [cid, `ipfs://${cid}`, `ipfs://ipfs/${cid}`, `ipfs/${cid}`, `https://gateway.pinata.cloud/ipfs/${cid}`, `https://ipfs.io/ipfs/${cid}?filename=nft.png`]) {
      expect(parseIpfsReference(source)).toEqual({ cid, path: "" });
    }
    expect(parseIpfsReference(`https://${v1}.ipfs.dweb.link/Art%20One/a.PNG`)).toEqual({ cid: v1, path: "/Art%20One/a.PNG" });
  });
  it("uses only configured gateway origins and preserves encoded paths", () => {
    const base = "https://images.example/ipfs/";
    const ref = { cid, path: "/a%20b/file.png" };
    expect(parseIpfsReference(`${base}${cid}${ref.path}`)).toBeNull();
    expect(parseIpfsReference(`${base}${cid}${ref.path}`, [base])).toEqual(ref);
    expect(ipfsGatewayUrl(ref, base)).toBe(`${base}${cid}${ref.path}`);
  });
  it("rejects traversal, encoded separators, controls and transform queries", () => {
    for (const path of ["/../a", "/%2e%2e/a", "/%252e%252e/a", "/a%2Fb", "/a%255cb", "/a%00", "/a\\b", "/a//b", "/a%zz", "/a/", "/a?x=1"]) expect(validateIpfsPath(path)).toBe(false);
    for (const source of [`https://gateway.pinata.cloud/ipfs/${cid}/../a.png`, `ipfs://${cid}?format=car`, `https://user:pass@gateway.pinata.cloud/ipfs/${cid}`, `ipfs://${cid}#x`, `ipfs://${cid}?filename=%00`, `ipfs://${cid}?filename=%7F`]) expect(parseIpfsReference(source)).toBeNull();
  });
  it("accepts public HTTPS path gateways only", () => {
    expect(validIpfsGateway("https://images.example/ipfs/")).toBe(true);
    for (const base of ["http://images.example/ipfs/", "https://127.0.0.1/ipfs/", "https://10.1.1.1/ipfs/", "https://172.20.1.1/ipfs/", "https://images.example/ipfs/?x=1", "https://images.example/", "https://user@images.example/ipfs/"]) expect(validIpfsGateway(base)).toBe(false);
  });
});

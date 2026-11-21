import { afterEach, expect, it, vi } from "vitest";
import { LEGACY_IPFS_GATEWAY, PUBLIC_IPFS_GATEWAY } from "@aggro/types";
import { browserGatewayUrl } from "./ipfs-gateway";

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
afterEach(() => vi.unstubAllEnvs());
it("routes every valid IPFS source through one API URL without provider credentials", () => {
  vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.qa.example");
  const content = `${cid}/Art%20One.png?filename=art%20one.png`;
  for (const source of [`${LEGACY_IPFS_GATEWAY}${content}`, `${PUBLIC_IPFS_GATEWAY}${content}`, `ipfs://${content}`, `ipfs://ipfs/${content}`, content]) {
    const result = browserGatewayUrl(source);
    expect(result).toBe(`https://api.qa.example/ipfs/${content}`);
    expect(result).not.toMatch(/pinataGatewayToken|mypinata|token|key/i);
    expect(browserGatewayUrl(result)).toBe(result);
  }
});
it("does not proxy ordinary, private or malformed references", () => {
  for (const source of ["https://cdn.example/art.png", "https://api.aggro.pro/media/owner", LEGACY_IPFS_GATEWAY.replace(".cloud/", ".cloud.evil/"), "/art/token.svg"]) expect(browserGatewayUrl(source)).toBe(source);
  for (const source of [`${LEGACY_IPFS_GATEWAY}${cid}/../art.png`, `${LEGACY_IPFS_GATEWAY}invalid`]) expect(browserGatewayUrl(source)).toBe("");
});
it("never yields a gateway URL for a stored ipfs:// reference, valid or not", () => {
  vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.qa.example");
  expect(browserGatewayUrl(`ipfs://${cid}/a.png?filename=a.png`)).toBe(`https://api.qa.example/ipfs/${cid}/a.png?filename=a.png`);
  // A reference that fails CID validation has no fetchable form.
  expect(browserGatewayUrl("ipfs://QmHash")).toBe("");
  expect(browserGatewayUrl(`ipfs://${cid}/../a.png`)).toBe("");
});
it("encodes spaces and non-ASCII path text once, in every stored form", () => {
  vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.aggro.pro");
  const api = `https://api.aggro.pro/ipfs/${cid}`;
  const gateway = `https://gateway.pinata.cloud/ipfs/${cid}`;
  for (const [tail, want] of [
    ["/a b.png", "/a%20b.png"], ["/ártwork.png", "/%C3%A1rtwork.png"], ["/a (1).png", "/a%20(1).png"],
    ["/a%20b.png", "/a%20b.png"], ["/a%C3%A1.png?filename=a.png", "/a%C3%A1.png?filename=a.png"], ["/ártwork b.png?filename=a.png", "/%C3%A1rtwork%20b.png?filename=a.png"],
  ] as const) {
    expect(browserGatewayUrl(`ipfs://${cid}${tail}`), tail).toBe(api + want);
    expect(browserGatewayUrl(gateway + tail), tail).toBe(api + want);
  }
  // A fragment or a non-filename query is still not deliverable.
  for (const tail of ["/a#b.png", "/a.png?download=1", "/a.png?filename=a b"]) expect(browserGatewayUrl(`ipfs://${cid}${tail}`), tail).toBe("");
});
it("serves a base32upper CIDv1 lowercased and leaves storage untouched", () => {
  vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.aggro.pro");
  const lower = "bafybeigdyrzt5sfp7udm7hu76uh7y26nf3efuylqabf3oclgtqy55fbzdi";
  expect(browserGatewayUrl(`ipfs://${lower.toUpperCase()}/a.png`)).toBe(`https://api.aggro.pro/ipfs/${lower}/a.png`);
  expect(browserGatewayUrl(`https://gateway.pinata.cloud/ipfs/${lower.toUpperCase()}`)).toBe(`https://api.aggro.pro/ipfs/${lower}`);
});

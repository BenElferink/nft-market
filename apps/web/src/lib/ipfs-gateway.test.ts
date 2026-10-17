import { afterEach, expect, it, vi } from "vitest";
import { DEDICATED_IPFS_GATEWAY, PUBLIC_IPFS_GATEWAY } from "@aggro/types";
import { browserGatewayUrl } from "./ipfs-gateway";

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
afterEach(() => vi.unstubAllEnvs());
it("routes every valid IPFS source through one API URL without provider credentials", () => {
  vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.qa.example");
  const content = `${cid}/Art%20One.png?filename=art%20one.png`;
  for (const source of [`${DEDICATED_IPFS_GATEWAY}${content}`, `${PUBLIC_IPFS_GATEWAY}${content}`, `ipfs://${content}`, `ipfs://ipfs/${content}`, content]) {
    const result = browserGatewayUrl(source);
    expect(result).toBe(`https://api.qa.example/ipfs/${content}`);
    expect(result).not.toMatch(/pinataGatewayToken|mypinata|token|key/i);
    expect(browserGatewayUrl(result)).toBe(result);
  }
});
it("does not proxy ordinary, private or malformed references", () => {
  for (const source of ["https://cdn.example/art.png", "https://api.aggro.pro/media/owner", DEDICATED_IPFS_GATEWAY.replace(".cloud/", ".cloud.evil/"), `${DEDICATED_IPFS_GATEWAY}${cid}/../art.png`, `${DEDICATED_IPFS_GATEWAY}invalid`, "/art/token.svg"]) expect(browserGatewayUrl(source)).toBe(source);
});

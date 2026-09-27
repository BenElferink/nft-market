import { afterEach, describe, expect, it, vi } from "vitest";
import { fetchKoiosMetadata, koiosAssetInfoUrl } from "./koios.ts";

const policy = "ab".repeat(28);
const assetName = "486f43303030";
const unit = `${policy}${assetName}`;

describe("Koios asset metadata", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("uses the mainnet asset_info endpoint", () => {
    expect(koiosAssetInfoUrl({ NEXT_PUBLIC_NETWORK: "mainnet" })).toBe(
      "https://api.koios.rest/api/v1/asset_info",
    );
    expect(koiosAssetInfoUrl({ NEXT_PUBLIC_NETWORK: "preview" })).toBeNull();
  });

  it("maps a mint-metadata row onto the asset unit", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json([
          {
            policy_id: policy,
            asset_name: assetName,
            minting_tx_metadata: {
              "721": { [policy]: { HoC000: { name: "Founders Coin", image: "ipfs://QmMint" } } },
            },
          },
        ]),
      ),
    );
    const found = await fetchKoiosMetadata([unit], { NEXT_PUBLIC_NETWORK: "mainnet" });
    expect(found.get(unit)?.meta.name).toBe("Founders Coin");
    expect(found.get(unit)?.meta.image).toBe("https://ipfs.io/ipfs/QmMint");
  });

  it("throws when Koios is unavailable so the job retries", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("busy", { status: 429 })));
    await expect(fetchKoiosMetadata([unit], { NEXT_PUBLIC_NETWORK: "mainnet" })).rejects.toThrow(/429/);
  });
});

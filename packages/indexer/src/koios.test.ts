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
    expect(found.get(unit)?.meta.image).toBe("https://gateway.pinata.cloud/ipfs/QmMint");
  });

  it("splits a batch Koios rejects as too large", async () => {
    const other = "cd".repeat(28);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_url: string, init: { body: string }) => {
        const body = JSON.parse(init.body) as { _asset_list: string[][] };
        if (body._asset_list.length > 1) return new Response("too big", { status: 413 });
        const [policyId, asset] = body._asset_list[0] ?? [];
        return Response.json([
          {
            policy_id: policyId,
            asset_name: asset,
            minting_tx_metadata: {
              "721": { [policyId ?? ""]: { HoC000: { name: "One", image: "ipfs://QmOne" } } },
            },
          },
        ]);
      }),
    );
    const found = await fetchKoiosMetadata([unit, `${other}${assetName}`], { NEXT_PUBLIC_NETWORK: "mainnet" });
    expect(found.get(unit)?.meta.image).toBe("https://gateway.pinata.cloud/ipfs/QmOne");
    expect(found.get(`${other}${assetName}`)?.meta.name).toBe("One");
  });

  it("throws when Koios stays rate-limited after bounded backoff retries", async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn(async () => new Response("busy", { status: 429 }));
    vi.stubGlobal("fetch", fetchMock);
    const pending = expect(fetchKoiosMetadata([unit], { NEXT_PUBLIC_NETWORK: "mainnet" })).rejects.toThrow(/429/);
    await vi.runAllTimersAsync();
    await pending;
    expect(fetchMock).toHaveBeenCalledTimes(4);
    vi.useRealTimers();
  });

  it("retries Koios 429 with backoff and succeeds on a later attempt", async () => {
    vi.useFakeTimers();
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response("busy", { status: 429 }))
      .mockResolvedValueOnce(new Response("busy", { status: 429 }))
      .mockResolvedValueOnce(
        Response.json([
          {
            policy_id: policy,
            asset_name: assetName,
            minting_tx_metadata: {
              "721": { [policy]: { HoC000: { name: "After retry", image: "ipfs://QmRetry" } } },
            },
          },
        ]),
      );
    vi.stubGlobal("fetch", fetchMock);
    const pending = fetchKoiosMetadata([unit], { NEXT_PUBLIC_NETWORK: "mainnet" });
    await vi.runAllTimersAsync();
    const found = await pending;
    expect(found.get(unit)?.meta.name).toBe("After retry");
    expect(fetchMock).toHaveBeenCalledTimes(3);
    vi.useRealTimers();
  });
});

import { describe, expect, it } from "vitest";
import {
  assetPath,
  chainFromSegment,
  collectionApiPath,
  collectionMintImageApiPath,
  collectionPath,
  collectionSettingsPath,
  walletHoldingsApiPath,
  walletPath,
} from "./routes.ts";

describe("entity routes", () => {
  it("namespaces collection, asset, and wallet desks by chain id", () => {
    expect(collectionPath("abc")).toBe("/collections/cardano/abc");
    expect(collectionPath("abc", "midnight")).toBe("/collections/midnight/abc");
    expect(collectionSettingsPath("abc", "midnight")).toBe("/collections/midnight/abc/settings");
    expect(collectionApiPath("abc", "cardano")).toBe("/api/collections/cardano/abc");
    expect(collectionMintImageApiPath("abc", "midnight")).toBe("/api/collections/midnight/abc/mint-image");
    expect(assetPath("unit1")).toBe("/asset/cardano/unit1");
    expect(assetPath("unit1", "midnight", { migrate: true })).toBe("/asset/midnight/unit1?migrate=1");
    expect(assetPath("unit1", "cardano", { migrate: "1" })).toBe("/asset/cardano/unit1?migrate=1");
    expect(
      walletPath(
        "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
      ),
    ).toBe(
      "/wallet/cardano/addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    );
    expect(walletPath("bc1qaggro")).toBe("/wallet/cardano/bc1qaggro");
    expect(walletPath("DAggro")).toBe("/wallet/cardano/DAggro");
    expect(walletPath("addr/odd?x")).toBe("/wallet/cardano/addr%2Fodd%3Fx");
    expect(walletPath("")).toBe("/wallet/cardano");
    expect(walletHoldingsApiPath("addr_test1qz0")).toBe(
      "/api/wallet/cardano/holdings?address=addr_test1qz0",
    );
    expect(chainFromSegment("cardano")).toBe("cardano");
    expect(chainFromSegment("midnight")).toBe("midnight");
    expect(chainFromSegment("nope")).toBeUndefined();
  });
});

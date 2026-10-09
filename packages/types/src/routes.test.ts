import { describe, expect, it } from "vitest";
import { SERVICE_ADDRESS } from "./constants.ts";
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
    expect(walletPath(SERVICE_ADDRESS)).toBe(`/wallet/cardano/${SERVICE_ADDRESS}`);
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

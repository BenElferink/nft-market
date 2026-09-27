import { describe, expect, it } from "vitest";
import { namespacedCatalogId, namespacedIndexId } from "./migrate-chain-ids.ts";

describe("namespacedCatalogId", () => {
  it("prefixes unprefixed Cardano catalog ids and skips chain-namespaced ones", () => {
    const policy = "ab".repeat(28);
    expect(namespacedCatalogId(policy)).toBe(`cardano:${policy}`);
    expect(namespacedCatalogId(`cardano:${policy}`)).toBeNull();
    expect(namespacedCatalogId("bitcoin:ord-1")).toBeNull();
    expect(namespacedCatalogId("jpg-v3:ask:1")).toBe("cardano:jpg-v3:ask:1");
  });
});

describe("namespacedIndexId", () => {
  it("uses hyphenated index singletons, not catalog colons", () => {
    expect(namespacedIndexId("run")).toBe("cardano-run");
    expect(namespacedIndexId("home")).toBe("cardano-home");
    expect(namespacedIndexId("cursor", "bitcoin")).toBe("bitcoin-cursor");
  });
});

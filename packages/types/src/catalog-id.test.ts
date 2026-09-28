import { describe, expect, it } from "vitest";
import {
  catalogDocId,
  catalogDocIdCandidates,
  catalogLocalId,
  indexStateDocId,
  indexStateDocIdCandidates,
  isCardanoPolicyId,
  parseCatalogDocId,
  splitCardanoUnit,
} from "./catalog-id.ts";

describe("catalog ids", () => {
  it("namespaces collection and asset docs by chain without double-prefixing", () => {
    const policy = "ab".repeat(28);
    expect(catalogDocId("cardano", policy)).toBe(`cardano:${policy}`);
    expect(catalogDocId("cardano", `cardano:${policy}`)).toBe(`cardano:${policy}`);
    expect(catalogDocId("midnight", policy)).toBe(`midnight:${policy}`);
    expect(catalogLocalId(`midnight:${policy}`)).toBe(policy);
    expect(parseCatalogDocId("jpg-v3:ask:1")).toEqual({
      chain: "cardano",
      localId: "jpg-v3:ask:1",
    });
    expect(catalogDocId("cardano", "jpg-v3:ask:1")).toBe("cardano:jpg-v3:ask:1");
    expect(catalogDocIdCandidates("cardano", policy)).toEqual([`cardano:${policy}`, policy]);
    expect(catalogDocIdCandidates("midnight", "ord-1")).toEqual(["midnight:ord-1"]);
  });

  it("keeps Cardano index singletons readable after the chain prefix", () => {
    expect(indexStateDocId("run", "cardano")).toBe("cardano-run");
    expect(indexStateDocIdCandidates("home", "cardano")).toEqual(["cardano-home", "home"]);
    expect(indexStateDocIdCandidates("cursor", "midnight")).toEqual(["midnight-cursor"]);
  });

  it("splits Cardano units and rejects short ids as policies", () => {
    const policy = "cd".repeat(28);
    expect(splitCardanoUnit(`${policy}416c706861`)).toEqual({
      policyId: policy,
      assetName: "416c706861",
    });
    expect(isCardanoPolicyId(policy)).toBe(true);
    expect(isCardanoPolicyId("deadbeef")).toBe(false);
  });
});

import { describe, expect, it } from "vitest";
import type { CollectionRecord } from "@aggro/types";
import { collectionArt } from "./collection-art";

const base = { policyId: "a".repeat(56), title: "Art", logo: "", banner: "", latestMintImage: "ipfs://QmHash" } as CollectionRecord;
describe("collection artwork", () => {
  it("uses the initial known mint image without a lookup", () => {
    expect(collectionArt(base)).toEqual({ logo: "https://gateway.pinata.cloud/ipfs/QmHash", banner: "https://gateway.pinata.cloud/ipfs/QmHash" });
  });
  it("preserves owner artwork and uses an explicit mint preview for missing fields", () => {
    expect(collectionArt({ ...base, logo: "https://cdn.example/logo.png" }, "ipfs://Different")).toEqual({ logo: "https://cdn.example/logo.png", banner: "https://gateway.pinata.cloud/ipfs/Different" });
  });
  it("does not replace owner-locked empty fields with mint artwork", () => {
    expect(collectionArt({ ...base, mediaOwnerSet: true })).toEqual({ logo: "", banner: "" });
  });
});

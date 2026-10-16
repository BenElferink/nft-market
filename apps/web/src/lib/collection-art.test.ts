import { describe, expect, it } from "vitest";
import type { CollectionRecord } from "@aggro/types";
import { collectionArt } from "./collection-art";

const delivery = { small: "https://media.example/small", large: "https://media.example/large" };
const base = { policyId: "a".repeat(56), title: "Art", logo: "", banner: "", latestMintImage: "ipfs://QmHash", latestMintImageDelivery: delivery } as CollectionRecord;
describe("collection preview delivery", () => {
  it("uses initial known mint media and its descriptor without a lookup", () => {
    expect(collectionArt(base)).toEqual({ logo: "https://gateway.pinata.cloud/ipfs/QmHash", banner: "https://gateway.pinata.cloud/ipfs/QmHash", logoDelivery: delivery, bannerDelivery: delivery });
  });
  it("keeps descriptors attached to the chosen source", () => {
    const own = { small: "https://media.example/own-small", large: "https://media.example/own-large" };
    expect(collectionArt({ ...base, logo: "https://cdn.example/logo.png", logoDelivery: own }).logoDelivery).toEqual(own);
    expect(collectionArt(base, "ipfs://Different").logoDelivery).toBeUndefined();
  });
  it("does not replace an owner-locked empty field with mint artwork", () => {
    const art = collectionArt({ ...base, mediaOwnerSet: true });
    expect(art.logo).toBe(""); expect(art.logoDelivery).toBeUndefined();
  });
});

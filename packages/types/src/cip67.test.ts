import { describe, expect, it } from "vitest";
import { CIP67_LABEL, cip67Label, isCip68AssetName, nftIdentityKey } from "./cip67.ts";

describe("CIP-67 labels", () => {
  it("reads reference and user NFT prefixes and pairs them as one NFT", () => {
    const suffix = "416c706861";
    expect(cip67Label(`${CIP67_LABEL.userNft}${suffix}`)).toBe(222);
    expect(cip67Label(`${CIP67_LABEL.referenceNft}${suffix}`)).toBe(100);
    expect(isCip68AssetName(`${CIP67_LABEL.userNft}${suffix}`)).toBe(true);
    expect(isCip68AssetName(suffix)).toBe(false);
    const policy = "aa";
    expect(nftIdentityKey(policy, `${CIP67_LABEL.userNft}${suffix}`)).toBe(
      nftIdentityKey(policy, `${CIP67_LABEL.referenceNft}${suffix}`),
    );
    expect(nftIdentityKey(policy, suffix)).toBe(`${policy}${suffix}`);
  });
});

import { describe, expect, it } from "vitest";
import { metadataFromOnchain, needsAssetMetadata } from "./metadata.ts";

describe("CIP-25 metadata", () => {
  it("joins chunked image urls and reads files/traits", () => {
    const meta = metadataFromOnchain({
      name: "SpaceBud #10",
      image: ["ipfs://", "QmHash"],
      mediaType: "image/png",
      description: ["A ", "bud"],
      files: [{ src: "ipfs://QmClip", mediaType: "video/mp4", name: "clip" }],
      attributes: { Background: "Violet", Class: "Scout" },
    });
    expect(meta.name).toBe("SpaceBud #10");
    expect(meta.image).toBe("https://gateway.pinata.cloud/ipfs/QmHash");
    expect(meta.description).toBe("A bud");
    expect(meta.files?.map((file) => file.src)).toEqual([
      "https://gateway.pinata.cloud/ipfs/QmHash",
      "https://gateway.pinata.cloud/ipfs/QmClip",
    ]);
    expect(meta.traits).toEqual([
      { trait: "Background", value: "Violet" },
      { trait: "Class", value: "Scout" },
    ]);
  });

  it("skips Blockfrost when an image is already stored", () => {
    expect(needsAssetMetadata({ image: "https://gateway.pinata.cloud/ipfs/Qm" })).toBe(false);
    expect(needsAssetMetadata({ image: "" })).toBe(true);
  });
});

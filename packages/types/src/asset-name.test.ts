import { describe, expect, it } from "vitest";
import { CIP67_LABEL } from "./cip67.ts";
import { decodeAssetName, displayAssetName } from "./asset-name.ts";

describe("decodeAssetName", () => {
  it("reads UTF-8 hex and CIP-67 payloads", () => {
    expect(decodeAssetName("416c706861")).toBe("Alpha");
    expect(decodeAssetName(`${CIP67_LABEL.userNft}416c706861`)).toBe("Alpha");
    expect(displayAssetName("48656c6c6f")).toBe("Hello");
  });

  it("keeps non-UTF-8 hex", () => {
    expect(decodeAssetName("ffff")).toBe("ffff");
    expect(decodeAssetName("")).toBe("");
  });
});

import { describe, expect, it } from "vitest";
import { jpgPairProceedsTag } from "./jpg-pair-minimum.ts";
import { bytesToHex } from "./hex.ts";

describe("source-bound JPG pair proceeds marker", () => {
  it("matches the independent Go vector and both exact refs", () => {
    const ask={txHash:"ab".repeat(32),index:7},offer={txHash:"cd".repeat(32),index:65535};
    expect(bytesToHex(jpgPairProceedsTag(ask,offer))).toBe("d6479bf43e30d9d7acedc162149bfa37e1a929097f5f55fb0d5e3b98fe6008d2");
    expect(jpgPairProceedsTag(offer,ask)).not.toEqual(jpgPairProceedsTag(ask,offer));
    expect(jpgPairProceedsTag({...ask,index:8},offer)).not.toEqual(jpgPairProceedsTag(ask,offer));
    expect(jpgPairProceedsTag(ask,{...offer,index:65534})).not.toEqual(jpgPairProceedsTag(ask,offer));
    expect(()=>jpgPairProceedsTag(ask,ask)).toThrow();
    for(const ref of [{...ask,index:-1},{...ask,index:65536},{...ask,index:0.5},{...ask,txHash:ask.txHash.toUpperCase()}]) expect(()=>jpgPairProceedsTag(ref,offer)).toThrow();
  });
});

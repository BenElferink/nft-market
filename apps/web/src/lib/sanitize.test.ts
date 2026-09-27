import { describe, expect, it } from "vitest";
import { parseAdaAmount, sanitizeAddress, sanitizeBps, sanitizeCollectionMediaRef, sanitizeMediaRef, sanitizeText, sanitizeUrl, sanitizeXUsername } from "./sanitize";

describe("sanitizeText", () => {
  it("strips tags and control chars", () => {
    expect(sanitizeText("<script>alert(1)</script>hi")).toBe("alert(1)hi");
    expect(sanitizeText("ok\u0000x")).toBe("okx");
  });
});

describe("sanitizeUrl", () => {
  it("keeps https and rejects javascript", () => {
    expect(sanitizeUrl("https://aggro.pro/x")).toBe("https://aggro.pro/x");
    expect(sanitizeUrl("javascript:alert(1)")).toBeUndefined();
    expect(sanitizeUrl("http://evil.test")).toBeUndefined();
  });
});

describe("sanitizeAddress", () => {
  it("accepts bech32-looking strings", () => {
    expect(sanitizeAddress("addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh").length).toBeGreaterThan(20);
    expect(sanitizeAddress("<img>")).toBe("");
  });
});

describe("sanitizeMediaRef", () => {
  it("allows same-origin media and art paths", () => {
    expect(sanitizeMediaRef("/media/abc-123")).toBe("/media/abc-123");
    expect(sanitizeMediaRef("/api/art/seed?kind=logo")).toContain("/api/art/");
    expect(sanitizeMediaRef("javascript:alert(1)")).toBe("");
  });
});

describe("sanitizeCollectionMediaRef", () => {
  it("keeps owner uploads and drops generated art or asset urls", () => {
    expect(sanitizeCollectionMediaRef("/media/abc-123")).toBe("/media/abc-123");
    expect(sanitizeCollectionMediaRef("/api/art/seed?kind=logo")).toBe("");
    expect(sanitizeCollectionMediaRef("https://ipfs.io/ipfs/Qm")).toBe("");
  });
});

describe("sanitizeXUsername", () => {
  it("stores a bare X username from a handle or profile URL", () => {
    expect(sanitizeXUsername("@aggro")).toBe("aggro");
    expect(sanitizeXUsername("https://x.com/BenElferink")).toBe("BenElferink");
    expect(sanitizeXUsername("not a handle")).toBeUndefined();
  });
});

describe("sanitizeBps", () => {
  it("treats missing, blank, and 0 as no royalty", () => {
    expect(sanitizeBps(undefined)).toBe(0);
    expect(sanitizeBps(null)).toBe(0);
    expect(sanitizeBps("")).toBe(0);
    expect(sanitizeBps(0)).toBe(0);
    expect(sanitizeBps("0")).toBe(0);
    expect(sanitizeBps(500)).toBe(500);
    expect(sanitizeBps(-1)).toBeNull();
    expect(sanitizeBps(10_001)).toBeNull();
  });
});

describe("parseAdaAmount", () => {
  it("parses ADA to lovelace", () => {
    const ok = parseAdaAmount("35.5");
    expect("lovelace" in ok && ok.lovelace).toBe(35_500_000n);
    expect("error" in parseAdaAmount("-1")).toBe(true);
    expect("error" in parseAdaAmount("1e9")).toBe(true);
  });
});

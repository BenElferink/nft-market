import { describe, expect, it } from "vitest";
import { collectionFiltersURL, collectionTraitsError, defaultCollectionFilters, parseCollectionFilters } from "./collection-discovery";

describe("collection discovery URLs", () => {
  it("round-trips the current filters without restoring prices, pagination or wallet identity", () => {
    const filters = { query: "Blue & Gold", sort: "name", dir: "desc", venue: "jpg-v3", traits: { Class: "Scout" } } as const;
    const url = new URL(collectionFiltersURL(new URL("https://aggro.test/collections/cardano/abc?other=keep#assets"), filters), "https://aggro.test");
    expect(parseCollectionFilters(url.searchParams)).toEqual(filters);
    expect(url.pathname).toBe("/collections/cardano/abc");
    expect(url.searchParams.get("other")).toBe("keep");
    expect(url.hash).toBe("#assets");
    expect([...url.searchParams.keys()]).not.toContain("wallet");
  });

  it("removes default fields and all duplicate owned parameters on Clear", () => {
    const url = new URL("https://aggro.test/collections/cardano/abc?q=a&q=b&sort=name&dir=desc&venue=tokhun&traits=[]&other=x#assets");
    expect(collectionFiltersURL(url, defaultCollectionFilters())).toBe("/collections/cardano/abc?other=x#assets");
    expect(parseCollectionFilters(new URLSearchParams())).toEqual(defaultCollectionFilters());
  });

  it("normalizes JPG's legacy key and rejects unknown enums and NUL search", () => {
    expect(parseCollectionFilters(new URLSearchParams("venue=jpg-v2")).venue).toBe("jpg-v3");
    expect(parseCollectionFilters(new URLSearchParams("q=%00&sort=amount&dir=sideways&venue=unknown"))).toEqual(defaultCollectionFilters());
    expect(parseCollectionFilters(new URLSearchParams({ q: "x".repeat(201) })).query).toBe("");
  });

  it("treats prototype-named metadata as ordinary attributes", () => {
    const traits = Object.fromEntries(["__proto__", "constructor", "toString"].map(key => [key, "Captain"]));
    const filters = { ...defaultCollectionFilters(), traits };
    const url = new URL(collectionFiltersURL(new URL("https://aggro.test/collections/cardano/abc"), filters), "https://aggro.test");
    const restored = parseCollectionFilters(url.searchParams);
    expect(Object.entries(restored.traits)).toEqual(Object.entries(traits));
    expect(Object.getPrototypeOf(restored.traits)).toBe(Object.prototype);
    expect(({} as Record<string, unknown>).Captain).toBeUndefined();
  });

  it.each(["{oops", "null", "{}", '[{"trait":"Class"}]', '[{"trait":"Class","value":"Captain","extra":1}]', '[{"trait":"Class","value":"Captain"},{"trait":"Class","value":"Scout"}]'])
    ("ignores a malformed trait selection: %s", (traits) => {
      expect(parseCollectionFilters(new URLSearchParams({ traits })).traits).toEqual({});
    });

  it("bounds trait count, raw size, UTF-8 text and NUL values before using URL data", () => {
    const parse = (rows: unknown) => parseCollectionFilters(new URLSearchParams({ traits: JSON.stringify(rows) })).traits;
    expect(Object.keys(parse(Array.from({ length: 20 }, (_, i) => ({ trait: String(i), value: "ok" }))))).toHaveLength(20);
    expect(parse(Array.from({ length: 21 }, (_, i) => ({ trait: String(i), value: "ok" })))).toEqual({});
    expect(parse([{ trait: "Class", value: "💎".repeat(129) }])).toEqual({});
    expect(parse([{ trait: "Class", value: "\0" }])).toEqual({});
    expect(parseCollectionFilters(new URLSearchParams({ traits: " ".repeat(16001) })).traits).toEqual({});
  });

  it("rejects new selections that cannot round-trip or would make the URL too large", () => {
    const twenty = Object.fromEntries(Array.from({ length: 20 }, (_, i) => [`Trait ${i}`, "ok"]));
    expect(collectionTraitsError(twenty)).toBeUndefined();
    expect(collectionTraitsError({ ...twenty, extra: "ok" })).toMatch(/at most 20/);
    expect(collectionTraitsError({ Class: "💎".repeat(129) })).toMatch(/too long/);
    expect(collectionTraitsError(Object.fromEntries(Array.from({ length: 20 }, (_, i) => [String(i), "x".repeat(500)])))).toMatch(/too long/);
    expect(collectionTraitsError({ Class: "\0" })).toBeDefined();
  });
});

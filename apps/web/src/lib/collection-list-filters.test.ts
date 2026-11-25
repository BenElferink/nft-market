import { describe, expect, it } from "vitest";
import { parseCollectionListFilters } from "./collection-list-filters";

const parse = (search: string) => parseCollectionListFilters(new URLSearchParams(search));

describe("parseCollectionListFilters", () => {
  it("returns the defaults for an empty address", () => {
    expect(parse("")).toEqual({ query: "", policy: "all", sort: "volume", dir: "desc", chain: undefined });
  });

  it("reads every filter", () => {
    expect(parse("q=ape&policy=locked&sort=floor&dir=asc&chain=cardano")).toEqual({ query: "ape", policy: "locked", sort: "floor", dir: "asc", chain: "cardano" });
    expect(parse("chain=all").chain).toBe("all");
  });

  it("ignores values it does not know and queries that are too long", () => {
    expect(parse("policy=x&sort=price&dir=sideways&chain=dogecoin")).toEqual({ query: "", policy: "all", sort: "volume", dir: "desc", chain: undefined });
    expect(parse(`q=${"a".repeat(201)}`).query).toBe("");
    expect(parse("q=a%00b").query).toBe("");
  });
});

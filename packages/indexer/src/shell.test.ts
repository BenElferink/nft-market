import { describe, expect, it } from "vitest";
import { toShellCatalog, SHELL_LISTING_CAP } from "./shell.ts";
import { seedCatalog } from "./seed.ts";

describe("toShellCatalog", () => {
  it("caps listings and keeps a listingCount", () => {
    const catalog = seedCatalog();
    const listings = Array.from({ length: SHELL_LISTING_CAP + 40 }, (_, i) => ({
      ...catalog.listings[0]!,
      id: `extra:${i}`,
      name: `N${i}`,
      listedAt: new Date(Date.now() - i * 1000).toISOString(),
    }));
    const shell = toShellCatalog({ ...catalog, listings });
    expect(shell.listings).toHaveLength(SHELL_LISTING_CAP);
    expect(shell.listingCount).toBe(listings.length);
    expect(shell.collections.length).toBe(catalog.collections.length);
  });
});

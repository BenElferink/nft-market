import { describe, expect, it } from "vitest";
import {
  buildHeroVenueBannerItems,
  filterHeroVenueBannerItems,
  HERO_VENUE_BANNER_ITEMS,
} from "./hero-venues";

describe("buildHeroVenueBannerItems", () => {
  it("lists Cardano venues alphabetically with a Midnight stub", () => {
    const items = buildHeroVenueBannerItems();
    expect(items.map((item) => item.label)).toEqual([
      "Aggro",
      "CNFT.io",
      "Crashr",
      "Flipr",
      "Genesis House",
      "Jam on Bread",
      "JPG Store",
      "Midnight coming soon",
      "Token Riot",
      "Tokhun",
      "Wayup",
    ]);
    expect(items.find((item) => item.label === "JPG Store")).toMatchObject({
      chain: "cardano",
    });
    expect(items.find((item) => item.soon)).toMatchObject({
      chain: "midnight",
      label: "Midnight coming soon",
    });
  });

  it("shows all chains for guests and filters to the connected chain", () => {
    expect(filterHeroVenueBannerItems(HERO_VENUE_BANNER_ITEMS, null).length).toBe(
      HERO_VENUE_BANNER_ITEMS.length,
    );
    const cardano = filterHeroVenueBannerItems(HERO_VENUE_BANNER_ITEMS, "cardano");
    expect(cardano.every((item) => item.chain === "cardano")).toBe(true);
    expect(cardano.some((item) => item.label === "Midnight coming soon")).toBe(false);
    expect(filterHeroVenueBannerItems(HERO_VENUE_BANNER_ITEMS, "midnight")).toEqual([
      expect.objectContaining({ label: "Midnight coming soon", chain: "midnight" }),
    ]);
  });
});

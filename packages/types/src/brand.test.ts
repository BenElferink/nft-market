import { describe, expect, it } from "vitest";
import {
  BRAND_MIDNIGHT,
  BRAND_CARDANO,
  BRAND_DOWN,
  BRAND_UP,
  BRAND_VIOLET,
  SITE_ACTIONS,
  SITE_BLURB,
  SITE_DESCRIPTION,
  SITE_HEADLINE,
  SITE_NAME,
} from "./brand.ts";

describe("site copy", () => {
  it("keeps the public tagline in one description", () => {
    expect(SITE_NAME).toBe("Aggro");
    expect(SITE_HEADLINE).toBe("One feed.");
    expect(SITE_ACTIONS).toBe("Buy • Sell • Offer • only on Aggro");
    expect(SITE_BLURB).toBe(
      "From every venue on Cardano - and Midnight coming soon.",
    );
    expect(SITE_DESCRIPTION).toBe(
      "One feed. Buy • Sell • Offer • only on Aggro From every venue on Cardano - and Midnight coming soon.",
    );
    expect(BRAND_VIOLET).toBe("#6d4aff");
    expect(BRAND_CARDANO).toBe("#3d6cf0");
    expect(BRAND_MIDNIGHT).toBe("#161221");
    expect(BRAND_UP).toBe("#0f9f6e");
    expect(BRAND_DOWN).toBe("#c45d82");
  });
});

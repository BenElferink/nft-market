import { describe, expect, it } from "vitest";
import {
  BRAND_BITCOIN,
  BRAND_CARDANO,
  BRAND_DOGE,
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
    expect(SITE_ACTIONS).toBe("Buy • Sell • Offer");
    expect(SITE_BLURB).toBe("From every venue, cross-chain, only on Aggro.");
    expect(SITE_DESCRIPTION).toBe(
      "One feed. Buy • Sell • Offer From every venue, cross-chain, only on Aggro.",
    );
    expect(BRAND_VIOLET).toBe("#6d4aff");
    expect(BRAND_CARDANO).toBe("#3d6cf0");
    expect(BRAND_BITCOIN).toBe("#f7931a");
    expect(BRAND_DOGE).toBe("#c9b07a");
    expect(BRAND_UP).toBe("#0f9f6e");
    expect(BRAND_DOWN).toBe("#c45d82");
  });
});

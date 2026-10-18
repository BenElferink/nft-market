import { test, expect } from "@playwright/test";
import { mkdir } from "node:fs/promises";
import { collectionPath, POLICY_HERO, prepareDesign, waitForLiveListings } from "./design-lock";

for (const width of [320, 390, 432, 433, 768, 1023, 1024, 1121, 1440]) {
  for (const theme of ["light", "dark"] as const) {
    test(`compact shopping and menu: ${width}px ${theme}`, async ({ page }) => {
      const errors: string[] = [];
      page.on("pageerror", error => errors.push(error.message));
      await prepareDesign(page, theme);
      await page.setViewportSize({ width, height: 865 });
      await page.goto("/", { waitUntil: "domcontentloaded" });
      await page.locator("header[data-ready=true]").waitFor();
      await waitForLiveListings(page);
      const listings = page.getByTestId("live-listings");
      const row = listings.getByTestId("market-listing-row").filter({ has: page.getByRole("link", { name: "Buy", exact: true }) }).first();
      await expect(row).toBeVisible();
      for (const id of ["live-listings", "recent-sales", "home-top-sales"])
        await expect(page.getByTestId(id).getByRole("button", { name: /favorites/i })).toHaveCount(0);
      const cart = row.getByRole("button", { name: "Add to cart", exact: true });
      await expect(cart).toHaveText("");
      await expect(cart.locator("svg")).toHaveCount(1);
      const buy = row.getByRole("link", { name: "Buy", exact: true });
      const price = row.locator("p.tabular");
      const [cartBox, buyBox, priceBox] = await Promise.all([cart.boundingBox(), buy.boundingBox(), price.boundingBox()]);
      expect(cartBox!.width).toBeGreaterThanOrEqual(44);
      expect(cartBox!.height).toBeGreaterThanOrEqual(44);
      expect(buyBox!.x).toBeGreaterThanOrEqual(priceBox!.x + priceBox!.width);
      expect(Math.abs((buyBox!.y + buyBox!.height / 2) - (priceBox!.y + priceBox!.height / 2))).toBeLessThan(14);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
      if ([320, 1121].includes(width)) {
        const directory = process.env.QA_EVIDENCE_DIR ?? "test-results/compact-market-controls";
        await mkdir(directory, { recursive: true });
        await listings.screenshot({ path: `${directory}/feed-${width}-${theme}.png` });
      }
      // The same desktop and drawer destinations share their underline recipe.
      await page.getByRole("button", { name: "Menu", exact: true }).click();
      const menu = page.getByTestId("site-menu");
      const appearance = menu.getByRole("region", { name: "Appearance" });
      const market = menu.getByRole("link", { name: "Market", exact: true });
      expect((await appearance.boundingBox())!.y).toBeLessThan((await market.boundingBox())!.y);
      await expect(market).toHaveAttribute("aria-current", "page");
      await expect(market).toHaveClass(/nav-tab/);
      expect(await market.evaluate(node => getComputedStyle(node, "::after").backgroundColor)).not.toBe("rgba(0, 0, 0, 0)");
      const help = menu.getByRole("button", { name: "About ambience", exact: true });
      await expect(menu.getByRole("tooltip")).toHaveCount(0);
      await help.focus();
      await expect(menu.getByRole("tooltip")).toContainText("Reduced-motion preferences always take priority.");
      await page.keyboard.press("Escape");
      await expect(menu.getByRole("tooltip")).toHaveCount(0);
      await expect(menu).toBeVisible();
      await help.click();
      await expect(menu.getByRole("tooltip")).toBeVisible();
      await menu.getByRole("heading", { name: "Appearance" }).click();
      await expect(menu.getByRole("tooltip")).toHaveCount(0);
      await page.keyboard.press("Escape");
      await expect(menu).toHaveCount(0);
      await expect(page.getByRole("button", { name: "Menu", exact: true })).toBeFocused();
      if (width >= 1024) {
        const search = page.locator("header").getByRole("combobox");
        await search.fill("Alpha");
        await expect(page.getByRole("button", { name: "Clear search", exact: true })).toHaveCount(1);
        // The browser's old cancel glyph occupied this area, left of our button.
        // Clicking there now keeps the query; only the explicit control clears it.
        const searchBox = (await search.boundingBox())!;
        await search.click({ position: { x: searchBox.width - 56, y: searchBox.height / 2 } });
        await expect(search).toHaveValue("Alpha");
        if (width === 1121) {
          const directory = process.env.QA_EVIDENCE_DIR ?? "test-results/compact-market-controls";
          await page.locator("header").screenshot({ path: `${directory}/search-${theme}.png` });
        }
        await page.getByRole("button", { name: "Clear search", exact: true }).click();
        await expect(search).toHaveValue("");
        await expect(search).toBeFocused();
      }
      expect(errors).toEqual([]);
    });
  }
}

for (const touch of [false, true]) for (const theme of ["light", "dark"] as const) {
  test(`inline collection utilities: ${touch ? "touch" : "mouse"} ${theme}`, async ({ browser, baseURL }) => {
    const context = await browser.newContext({ baseURL, hasTouch: touch, viewport: { width: touch ? 390 : 1121, height: 865 } });
    const page = await context.newPage();
    try {
      await prepareDesign(page, theme);
      await page.goto(collectionPath(POLICY_HERO), { waitUntil: "domcontentloaded" });
      await page.locator("header[data-ready=true]").waitFor();
      for (const control of [page.getByRole("button", { name: "Copy policy ID", exact: true }), page.getByRole("button", { name: "Re-sync collection", exact: true })]) {
        const box = (await control.boundingBox())!;
        expect(box.height).toBe(touch ? 44 : 32);
        expect(box.width).toBeGreaterThanOrEqual(touch ? 44 : 32);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
      if (touch) {
        await page.getByRole("button", { name: "Menu", exact: true }).tap();
        const menu = page.getByTestId("site-menu");
        await menu.getByRole("button", { name: "About ambience", exact: true }).tap();
        await expect(menu.getByRole("tooltip")).toBeVisible();
        await menu.getByRole("heading", { name: "Appearance" }).tap();
        await expect(menu.getByRole("tooltip")).toHaveCount(0);
      }
    } finally {
      await context.close();
    }
  });
}

import { test, expect } from "@playwright/test";
import { mkdir } from "node:fs/promises";
import { collectionPath, POLICY_HERO, prepareDesign, waitForHomeDesks } from "./design-lock";

for (const width of [320, 390, 432, 433, 768, 1023, 1024, 1121, 1440]) {
  for (const theme of ["light", "dark"] as const) {
    test(`historical asset cards and menu: ${width}px ${theme}`, async ({ page }) => {
      const errors: string[] = [];
      page.on("pageerror", error => errors.push(error.message));
      await prepareDesign(page, theme);
      await page.setViewportSize({ width, height: 865 });
      await page.goto("/", { waitUntil: "domcontentloaded" });
      await page.locator("header[data-ready=true]").waitFor();
      await waitForHomeDesks(page);
      const activity = page.getByTestId("home-activity-grid");
      const card = activity.getByTestId("activity-card").first();
      await expect(card).toBeVisible();
      await expect(card.getByTestId("activity-card-kind")).toBeVisible();
      await expect(card.getByTestId("venue-badge")).toBeVisible();
      for (const id of ["top-sold", "collection-discovery", "home-activity-grid"])
        await expect(page.getByTestId(id).getByRole("button", { name: /favorites|add to cart|^buy$/i })).toHaveCount(0);
      const box = (await card.boundingBox())!;
      const badge = (await card.getByTestId("activity-card-kind").boundingBox())!;
      expect(badge.x).toBeGreaterThanOrEqual(box.x);
      expect(badge.x + badge.width).toBeLessThanOrEqual(box.x + box.width);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
      if ([320, 1121].includes(width)) {
        const directory = process.env.QA_EVIDENCE_DIR ?? "test-results/compact-market-controls";
        await mkdir(directory, { recursive: true });
        await card.screenshot({ path: `${directory}/activity-${width}-${theme}.png` });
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
      // #379: the sync cell and its re-sync button render for every viewer; the API authorises writes.
      await expect(page.getByRole("button", { name: "Re-sync collection", exact: true })).toHaveCount(1);
      for (const control of [page.getByRole("button", { name: "Copy policy ID", exact: true })]) {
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

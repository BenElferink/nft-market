import { test, expect } from "@playwright/test";
import { assetPath, collectionPath, openDesign, POLICY_HERO, SEED_SELLER_STAKE, UNIT_ALPHA, walletPath, waitForHomeDesks } from "./design-lock";
import { assetCard, pageFits, accessibleCardRoute } from "./asset-card-assertions";

for (const theme of ["light", "dark"] as const) for (const width of [320, 639, 640, 1023, 1024, 1440]) {
  test(`shared asset card presentation ${width}px ${theme} preserves public routes and controls`, async ({ page }, testInfo) => {
    const errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.setViewportSize({ width, height: 900 });
    await openDesign(page, "/", theme);
    await waitForHomeDesks(page);
    const sold = page.getByTestId("sale-card").first();
    const history = page.getByTestId("activity-card").first();
    await assetCard(sold);
    await assetCard(history);
    await expect(sold).toContainText("Sold for");
    await expect(page.getByTestId("top-sold").getByRole("button", { name: /^buy$|add to cart/i })).toHaveCount(0);
    await expect(page.getByTestId("home-activity-grid").getByRole("button", { name: /^buy$|add to cart/i })).toHaveCount(0);
    await pageFits(page);
    if (width === 1440 && theme === "light") {
      await history.scrollIntoViewIfNeeded();
      await page.screenshot({ path: testInfo.outputPath("homepage-cards.png"), animations: "disabled" });
    }
    await accessibleCardRoute(page, history);
    await openDesign(page, collectionPath(POLICY_HERO), theme);
    const listings = page.getByTestId("asset-feed").getByTestId("listing-card");
    const alpha = listings.filter({ hasText: "Alpha" });
    await assetCard(alpha);
    await expect(alpha).toContainText("Current ask");
    await expect(alpha.getByTestId("listed-badge")).toHaveText("Listed");
    await expect(alpha.getByTestId("add-to-cart")).toBeEnabled();
    await expect(alpha.getByRole("button", { name: "Buy", exact: true })).toBeVisible();
    await expect(alpha.getByRole("link", { name: "Aggro Heroes", exact: true })).toHaveAttribute("href", collectionPath(POLICY_HERO));
    await expect(alpha.getByRole("link", { name: "Alpha", exact: true })).toHaveAttribute("href", assetPath(UNIT_ALPHA));
    const grid = page.getByTestId("asset-feed-list");
    const columns = await grid.locator(":scope > [data-index]").first().evaluate(element => getComputedStyle(element).gridTemplateColumns.split(" ").length);
    expect(columns).toBe(width < 640 ? 2 : width < 1024 ? 3 : 4);
    await pageFits(page);
    if (width === 320 || width === 1440) await alpha.screenshot({ path: testInfo.outputPath("collection-card.png"), animations: "disabled" });
    await alpha.getByTestId("add-to-cart").click();
    await expect(alpha.getByTestId("add-to-cart")).toHaveAccessibleName("Remove from cart");
    await page.locator("header").getByRole("button", { name: /cart, 1 items/i }).click();
    const cart = page.getByTestId("cart-drawer");
    await expect(cart).toBeVisible();
    await assetCard(cart.getByTestId("listing-card"));
    await cart.getByTestId("add-to-cart").click();
    await expect(cart.getByTestId("listing-card")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(cart).toHaveCount(0);
    await expect(page.locator("header").getByRole("button", { name: /^cart$/i })).toBeFocused();
    await accessibleCardRoute(page, alpha.getByRole("link", { name: "Alpha", exact: true }));
    await openDesign(page, walletPath(SEED_SELLER_STAKE), theme);
    const walletCard = page.getByTestId("wallet-asset").first();
    await assetCard(walletCard);
    await expect(walletCard.getByTestId("wallet-asset-status")).toHaveText("Listed");
    await page.getByRole("tab", { name: /^Unlisted / }).click();
    const unlisted = page.getByTestId("wallet-asset").first();
    await assetCard(unlisted);
    await expect(unlisted.getByTestId("wallet-asset-status")).toHaveText("Unlisted");
    await expect(unlisted.getByRole("button", { name: "List", exact: true })).toHaveCount(0);
    await pageFits(page);
    await openDesign(page, assetPath(UNIT_ALPHA), theme);
    await expect(page.getByTestId("asset-media-gallery")).toBeVisible();
    await expect(page.getByTestId("asset-market")).toBeVisible();
    await expect(page.locator('[data-asset-card="true"]')).toHaveCount(0);
    const gallery = (await page.getByTestId("asset-media").boundingBox())!;
    expect(Math.abs(gallery.width - gallery.height)).toBeLessThanOrEqual(2);
    await pageFits(page);
    expect(errors).toEqual([]);
  });
}

test("shared collection cards retain pagination and measured virtual rows", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 900 });
  await openDesign(page, collectionPath("e".repeat(52) + "0000"));
  const feed = page.getByTestId("asset-feed");
  const grid = page.getByTestId("asset-feed-list");
  await expect(feed).toHaveAttribute("data-total", "48");
  await assetCard(feed.getByTestId("listing-card").first());
  for (const total of [96, 125]) {
    await expect(async () => {
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
      await expect(feed).toHaveAttribute("data-total", String(total), { timeout: 1000 });
    }).toPass({ timeout: 30_000, intervals: [300] });
  }
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  await expect(async () => {
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    for (let step = 0; step < 6 && !(await feed.getByText("Scroll asset 124", { exact: true }).isVisible()); step++) {
      await page.evaluate(() => window.scrollBy(0, -400));
      await page.waitForTimeout(100);
    }
    await expect(feed.getByText("Scroll asset 124", { exact: true })).toBeVisible({ timeout: 500 });
  }).toPass({ timeout: 15_000, intervals: [200] });
  expect(Number(await feed.getAttribute("data-mounted"))).toBeLessThan(40);
  for (const width of [320, 640, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await expect.poll(() => grid.locator(":scope > [data-index]").evaluateAll(rows => rows.every((row, index) => index === 0 || row.getBoundingClientRect().top >= rows[index - 1].getBoundingClientRect().bottom - 1))).toBe(true);
    await pageFits(page);
  }
});


test("shared card badges retain token and burned details without covering status or rank", async ({ page, request }, testInfo) => {
  test.setTimeout(60_000);
  const api = `http://127.0.0.1:${process.env.PLAYWRIGHT_API_PORT ?? 43110}`;
  const quantity = "123456789".repeat(8);
  await request.post(`${api}/__fixture/asset-card-stress`, { data: { enabled: true } });
  await page.setViewportSize({ width: 320, height: 900 });
  try {
    for (const theme of ["light", "dark"] as const) {
      await openDesign(page, collectionPath(POLICY_HERO), theme);
      // A new browser query reads the stress payload without waiting for the
      // intentionally cached SSR collection snapshot to expire.
      await page.getByPlaceholder("Search assets", { exact: true }).fill("a");
      const token = page.getByTestId("listing-card").filter({ hasText: "Alpha" });
      const burned = page.getByTestId("listing-card").filter({ hasText: "Bravo" });
      const tokenKind = token.getByTestId("asset-kind-badge");
      await expect(tokenKind).toHaveAttribute("data-kind", "token");
      await assetCard(token);
      await assetCard(burned);
      expect((await tokenKind.getAttribute("title"))?.replace(/\D/g, "")).toBe(quantity);
      await expect(tokenKind.locator("span")).toHaveCSS("text-overflow", "ellipsis");
      expect(await tokenKind.locator("span").evaluate(element => element.scrollWidth > element.clientWidth)).toBe(true);
      await expect(burned.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "burned");
      await expect(burned.getByTestId("asset-kind-badge")).toHaveAttribute("title", "Burned");
      await token.screenshot({ path: testInfo.outputPath(`token-card-${theme}.png`), animations: "disabled" });
      await burned.screenshot({ path: testInfo.outputPath(`burned-card-${theme}.png`), animations: "disabled" });
      await expect(async () => {
        await openDesign(page, "/", theme);
        await expect(page.getByTestId("sale-card").first().getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "token", { timeout: 1000 });
      }).toPass({ timeout: 15_000, intervals: [500] });
      const ranked = page.getByTestId("sale-card").first();
      await assetCard(ranked);
      await expect(ranked.getByTestId("asset-card-badges")).toContainText("Sold");
      await expect(ranked.getByTestId("asset-card-badges")).toContainText("#1");
      await expect(ranked.getByTestId("asset-card-badges").getByTestId("asset-kind-badge")).toHaveCount(0);
      expect((await ranked.getByTestId("asset-kind-badge").getAttribute("title"))?.replace(/\D/g, "")).toBe(quantity);
      await ranked.screenshot({ path: testInfo.outputPath(`ranked-token-card-${theme}.png`), animations: "disabled" });
      await pageFits(page);
    }
  } finally {
    await request.post(`${api}/__fixture/asset-card-stress`, { data: { enabled: false } });
  }
});

import { test, expect } from "@playwright/test";
import { openDesign } from "./design-lock";

test.describe("responsive chrome", () => {
  test("320px uses a Menu drawer instead of inline chrome", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, "/");
    const header = page.locator("header");
    await expect(header.getByRole("button", { name: "Menu" })).toBeVisible();
    await expect(header.getByRole("link", { name: "Market" })).toHaveCount(0);
    await expect(header.getByRole("button", { name: /^cart$/i })).toHaveCount(0);
    await expect(header.getByTestId("global-search")).not.toBeVisible();
    await header.getByRole("button", { name: "Menu" }).click();
    const menu = page.getByTestId("site-menu");
    await expect(menu).toBeVisible();
    await expect(menu.getByRole("link", { name: "Market" })).toBeVisible();
    await expect(menu.getByRole("link", { name: "Collections" })).toBeVisible();
    await expect(menu.getByTestId("global-search")).toBeVisible();
    await expect(menu.getByRole("button", { name: /^cart$/i })).toBeVisible();
    await expect(menu.getByRole("radiogroup", { name: "Color mode" })).toBeVisible();
    await expect(menu.getByTestId("wallet-button")).toBeVisible();
    const headerBox = await header.boundingBox();
    expect(headerBox?.width).toBeLessThanOrEqual(320);
    expect(headerBox?.height).toBeLessThan(72);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
    const searchBox = await menu.getByTestId("global-search").boundingBox();
    expect(searchBox?.width).toBeLessThan(320);
  });

  test("390px hero stacks One feed, venue banner, and stats", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openDesign(page, "/");
    const copy = page.getByRole("heading", { name: /one feed/i });
    const banner = page.getByTestId("hero-venue-banner");
    const stats = page.getByText("24h volume", { exact: true });
    const copyBox = await copy.boundingBox();
    const bannerBox = await banner.boundingBox();
    const statsBox = await stats.boundingBox();
    expect(copyBox && bannerBox && statsBox).toBeTruthy();
    expect(copyBox!.y).toBeLessThan(bannerBox!.y);
    expect(bannerBox!.y).toBeLessThan(statsBox!.y);
    await expect(page.getByTestId("top-sold")).toBeVisible();
    await expect(page.getByTestId("listing-card").first()).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  });

  test("320px activity drawer keeps larger chips inside each row", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, "/");
    await page.getByRole("button", { name: "Menu" }).click();
    await page.getByTestId("site-menu").getByTestId("activity-toggle").click();
    const drawer = page.getByTestId("activity-drawer");
    await expect(drawer).toBeVisible();
    const row = drawer.getByTestId("activity-row").first();
    const chip = row.locator(".activity-chips .chip").first();
    await expect(chip).toHaveCSS("font-size", "12px");
    const widths = await row.evaluate((el) => ({
      row: el.clientWidth,
      content: el.scrollWidth,
      right: el.getBoundingClientRect().right,
      chipRight: el.querySelector(".activity-chips")?.getBoundingClientRect().right ?? 0,
    }));
    expect(widths.content).toBeLessThanOrEqual(widths.row);
    expect(widths.chipRight).toBeLessThanOrEqual(widths.right);
  });

  test("768px still uses the burger and keeps only the wordmark in the bar", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 768, height: 1024 });
    await openDesign(page, "/");
    const header = page.locator("header");
    await expect(header.getByRole("button", { name: "Menu" })).toBeVisible();
    await expect(header.getByRole("link", { name: "Market" })).toHaveCount(0);
    await expect(header.getByRole("button", { name: /^cart$/i })).toHaveCount(0);
    await expect(header.getByText("Aggro", { exact: true })).toBeVisible();
  });

  test("1024px shows inline nav and keeps the cart in the header", async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 768 });
    await openDesign(page, "/");
    await expect(page.locator("header").getByRole("button", { name: "Menu" })).toHaveCount(0);
    await expect(page.locator("header").getByRole("link", { name: "Market" })).toBeVisible();
    await expect(page.locator("header").getByRole("button", { name: /^cart$/i })).toBeVisible();
  });

  test("1440px hero keeps the venue banner between One feed and stats", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesign(page, "/");
    const copy = page.getByRole("heading", { name: /one feed/i });
    const banner = page.getByTestId("hero-venue-banner");
    const stats = page.getByText("Offer TVL", { exact: true });
    const copyBox = await copy.boundingBox();
    const bannerBox = await banner.boundingBox();
    const statsBox = await stats.boundingBox();
    expect(copyBox && bannerBox && statsBox).toBeTruthy();
    expect(bannerBox!.y).toBeGreaterThan(copyBox!.y);
    expect(statsBox!.y).toBeGreaterThan(bannerBox!.y);
    await expect(banner.getByText("Wayup").first()).toBeVisible();
    await expect
      .poll(async () => (await page.getByTestId("listing-card").first().boundingBox())?.width ?? 0)
      .toBeLessThan(400);
  });

  test("a sticky header still covers the top after a long scroll", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await openDesign(page, "/");
    await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
    const header = page.locator("header");
    await expect(header).toHaveCSS("position", "sticky");
    const box = await header.boundingBox();
    expect(box?.y).toBeLessThanOrEqual(1);
    await expect(header.getByTestId("pro-tag")).toBeVisible();
  });
});

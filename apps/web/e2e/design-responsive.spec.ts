import { test, expect } from "@playwright/test";
import { openDesign } from "./design-lock";

test.describe("responsive chrome", () => {
  test("320px keeps wallet and cart accessible and separates search from Menu", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, "/");
    const header = page.locator("header");
    await expect(header.getByRole("button", { name: "Menu" })).toBeVisible();
    await expect(header.getByRole("link", { name: "Market" })).not.toBeVisible();
    await expect(header.getByRole("button", { name: /^cart$/i })).toBeVisible();
    await expect(header.getByTestId("global-search")).not.toBeVisible();
    await header.getByRole("button", { name: "Menu" }).click();
    const menu = page.getByTestId("site-menu");
    await expect(menu).toBeVisible();
    await expect(menu.getByRole("link", { name: "Market" })).toBeVisible();
    await expect(menu.getByRole("link", { name: "Collections" })).toBeVisible();
    await expect(menu.getByRole("heading", { name: "Appearance" })).toBeVisible();
    await expect(menu.getByRole("radiogroup", { name: "Color mode" })).toBeVisible();
    await expect(menu.getByRole("button", { name: /interactive ambience/i })).toBeVisible();
    const headerBox = await header.boundingBox();
    expect(headerBox?.width).toBeLessThanOrEqual(320);
    expect(headerBox?.height).toBeLessThan(72);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
    await page.keyboard.press("Escape");
    await header.getByRole("button", { name: "Search", exact: true }).click();
    const searchDialog = page.getByTestId("site-search");
    await expect(searchDialog.getByTestId("global-search")).toBeFocused();
    const searchBox = await searchDialog.getByTestId("global-search").boundingBox();
    expect(searchBox?.width).toBeLessThan(320);
  });

  test("390px rankings and activity cards stay within the viewport", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openDesign(page, "/");
    const market = page.getByTestId("home-market");
    await expect(market.getByRole("heading", { name: "Top 10 collections", level: 2 })).toBeVisible();
    await expect(market.getByTestId("home-collections-list")).toBeVisible();
    await expect(market.getByTestId("top-sold-carousel")).toBeVisible();
    await expect(market.getByTestId("home-ranking-timeframe")).toBeVisible();
    await expect(page.getByTestId("activity-card").first()).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  });

  test("320px activity drawer keeps Signal badges inside each row", async ({ page }) => {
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

  test("768px keeps compact wallet, cart, search and menu in the bar", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 768, height: 1024 });
    await openDesign(page, "/");
    const header = page.locator("header");
    await expect(header.getByRole("button", { name: "Menu" })).toBeVisible();
    await expect(header.getByRole("link", { name: "Market" })).not.toBeVisible();
    await expect(header.getByRole("button", { name: /^cart$/i })).toBeVisible();
    await expect(header.getByText("Aggro", { exact: true })).toBeVisible();
  });

  test("1024px shows inline nav and keeps the cart in the header", async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 768 });
    await openDesign(page, "/");
    await expect(page.locator("header").getByRole("button", { name: "Menu" })).toBeVisible();
    await expect(page.locator("header").getByRole("link", { name: "Market" })).toBeVisible();
    await expect(page.locator("header").getByRole("button", { name: /^cart$/i })).toBeVisible();
  });

  test("1440px rankings and activity cards stay within the viewport", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesign(page, "/");
    const market = page.getByTestId("home-market");
    await expect(market.getByRole("heading", { name: "Top 10 collections", level: 2 })).toBeVisible();
    await expect(market.getByTestId("home-collections-list")).toBeVisible();
    await expect(market.getByTestId("top-sold-carousel")).toBeVisible();
    await expect(market.getByTestId("home-ranking-timeframe")).toBeVisible();
    await expect(page.getByTestId("activity-card").first()).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(1440);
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

test("320px collection catalog ranked titles remain readable", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 720 });
  await openDesign(page, "/collections");
  const collections = page.getByTestId("top-collections");
  const title = collections.getByTestId("collection-row-title").first();
  await title.scrollIntoViewIfNeeded();
  await expect(title).toBeVisible();
  expect((await title.boundingBox())?.width).toBeGreaterThanOrEqual(80);
  const row = collections.getByTestId("collection-row").first();
  await expect(row).toContainText("sales");
  await expect(row).toContainText("Floor");
  const volume = row.locator(".collection-volume");
  expect((await volume.boundingBox())!.y).toBeGreaterThan((await title.boundingBox())!.y);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
});

test("320px home ranking links retain readable titles and canonical routes", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 720 });
  await openDesign(page, "/");
  const market = page.getByTestId("home-market");
  const row = market.getByTestId("collection-discovery").getByTestId("collection-row").first();
  await expect(row).toBeVisible();
  await expect(row).toHaveAttribute("href", /\/collections\/cardano\/[a-f0-9]{56}$/);
  expect((await row.boundingBox())?.width).toBeGreaterThan(240);
  expect(await row.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
});

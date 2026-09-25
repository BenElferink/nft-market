import { test, expect } from "@playwright/test";
import { openDesign } from "./design-lock";

test.describe("responsive chrome", () => {
  test("320px uses a Menu instead of inline Market/Collections", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, "/");
    await expect(page.locator("header").getByRole("button", { name: "Menu" })).toBeVisible();
    await expect(page.locator("header nav").getByRole("link", { name: "Market" })).toHaveCount(0);
    await page.locator("header").getByRole("button", { name: "Menu" }).click();
    await expect(page.locator("header").getByRole("button", { name: "Menu" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    await expect(page.locator("header").getByRole("link", { name: "Market" })).toBeVisible();
    await expect(page.locator("header").getByRole("link", { name: "Collections" })).toBeVisible();
    const headerBox = await page.locator("header").boundingBox();
    expect(headerBox?.width).toBeLessThanOrEqual(320);
    const search = page.getByTestId("global-search");
    const searchBox = await search.boundingBox();
    expect(searchBox?.width).toBeLessThan(320);
  });

  test("390px hero is at least 30rem tall and copy stays on top", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openDesign(page, "/");
    const nexus = page.getByTestId("hero-nexus");
    const min = await nexus.evaluate((el) => getComputedStyle(el).minHeight);
    expect(min).toBe("480px");
    const copy = page.getByRole("heading", { name: /one feed/i });
    const copyBox = await copy.boundingBox();
    const nexusBox = await nexus.boundingBox();
    expect(copyBox && nexusBox).toBeTruthy();
    expect(copyBox!.y).toBeLessThan(nexusBox!.y);
    await expect(page.getByTestId("listing-card").first()).toBeVisible();
  });

  test("768px shows inline nav and keeps the cart in the header", async ({ page }) => {
    await page.setViewportSize({ width: 768, height: 1024 });
    await openDesign(page, "/");
    await expect(page.locator("header").getByRole("button", { name: "Menu" })).toHaveCount(0);
    await expect(page.locator("header").getByRole("link", { name: "Market" })).toBeVisible();
    await expect(page.locator("header").getByRole("button", { name: /^cart$/i })).toBeVisible();
  });

  test("1440px hero copy sits left of a wide nexus", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesign(page, "/");
    const copy = page.getByRole("heading", { name: /one feed/i });
    const nexus = page.getByTestId("hero-nexus");
    const copyBox = await copy.boundingBox();
    const nexusBox = await nexus.boundingBox();
    expect(copyBox && nexusBox).toBeTruthy();
    expect(copyBox!.x).toBeLessThan(nexusBox!.x);
    expect(nexusBox!.width).toBeGreaterThan(480);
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

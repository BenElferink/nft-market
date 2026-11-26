import { test, expect, type Page } from "@playwright/test";
import { openDesign, SEED_SELLER_STAKE } from "./design-lock";
import { backRestores, elements, keyboardPath, median, nestedScrollers, toBottom, total } from "./window-feed-helpers";

// All-collections and wallet grids on the window feed (archived NFT-456); favorites needs a wallet session: favorites-window-feed.spec.ts.
test.setTimeout(180_000);

const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43110)}`;
const PAGE = 48;

test.afterEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/browse`, { data: { large: false } });
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
});

test.describe("all collections", () => {
  test.beforeEach(async ({ request }) => {
    await request.post(`${apiURL}/__fixture/browse`, { data: { long: true } });
  });

  async function open(page: Page) {
    const feed = page.getByTestId("collection-feed");
    // Production keeps collection reads for 30 seconds: wait out an earlier spec's small catalog.
    await expect(async () => {
      await openDesign(page, "/collections");
      await expect(feed).toHaveAttribute("data-total", String(PAGE), { timeout: 1000 });
    }).toPass({ timeout: 40_000, intervals: [1000] });
    return feed;
  }

  test("no nested scroller, and 30 pages stay within the DOM budget", async ({ page }) => {
    const feed = await open(page);
    await expect(page.getByTestId("collection-feed-list")).toHaveCSS("overflow-y", "visible");
    expect(await nestedScrollers(page)).toEqual([]);
    const doms: { page: number; feed: number }[] = [];
    const target = 30 * PAGE;
    for (let guard = 0; guard < 400 && (await total(feed)) < target; guard++) {
      await toBottom(page);
      const more = page.getByTestId("collection-load-more");
      if (await more.isVisible()) await more.click();
      await page.waitForTimeout(150);
      if ((await total(feed)) >= 8 * PAGE) doms.push(await elements(feed));
    }
    expect(await total(feed)).toBeGreaterThanOrEqual(target);
    expect(await nestedScrollers(page)).toEqual([]);
    const third = Math.floor(doms.length / 3);
    for (const scope of ["feed", "page"] as const) {
      const series = doms.map(sample => sample[scope]);
      expect(median(series.slice(-third)), `${scope} DOM, ${JSON.stringify(series)}`).toBeLessThanOrEqual(median(series.slice(0, third)) * 1.1);
      expect(Math.max(...series)).toBeLessThanOrEqual(2000);
    }
    expect(Number(await feed.getAttribute("data-resident-pages")) * PAGE).toBeLessThanOrEqual(960);
    expect(Number(await feed.getAttribute("data-mounted"))).toBeLessThan(60);
  });

  test("the footer is reachable at the first checkpoint", async ({ page }) => {
    const feed = await open(page);
    const more = page.getByTestId("collection-load-more");
    await expect(async () => {
      await toBottom(page);
      await expect(more).toBeVisible({ timeout: 800 });
    }).toPass({ timeout: 40_000, intervals: [300] });
    expect(await total(feed)).toBe(6 * PAGE);
    await toBottom(page);
    await expect(page.locator("footer").last()).toBeInViewport();
    await expect(more).toBeInViewport();
    const before = await total(feed);
    await page.waitForTimeout(1200);
    expect(await total(feed)).toBe(before);
    await more.click();
    await expect.poll(() => total(feed)).toBeGreaterThan(before);
  });

  test("keyboard: skip link lands past the list, Tab walks through unmounted rows", async ({ page }) => {
    await open(page);
    await keyboardPath(page, 7);
  });

  test("Back restores the scroll position to within a row", async ({ page }) => {
    const feed = await open(page);
    await backRestores(page, feed, ".collection-card", "h2", /\/collections\/cardano\//);
    expect(await total(feed)).toBeGreaterThan(PAGE);
  });

  test("a new navigation to the list starts at the top", async ({ page }) => {
    const feed = await open(page);
    await toBottom(page);
    await page.waitForTimeout(800);
    await page.goto("/protocol", { waitUntil: "domcontentloaded" });
    await page.goto("/collections", { waitUntil: "domcontentloaded" });
    await expect(feed).toBeVisible();
    await expect.poll(() => total(feed)).toBe(PAGE);
    expect(await page.evaluate(() => scrollY)).toBeLessThan(50);
  });
});

test.describe("wallet", () => {
  const path = `/wallet/cardano/${SEED_SELLER_STAKE}`;

  test.beforeEach(async ({ request }) => {
    await request.post(`${apiURL}/__fixture/browse`, { data: { wallet: true } });
  });

  async function open(page: Page, tab: "listed" | "unlisted") {
    await openDesign(page, path);
    if (tab === "unlisted") await page.getByRole("tab", { name: /^Unlisted/ }).click();
    const feed = page.getByTestId("wallet-feed").filter({ visible: true });
    await expect(feed).toBeVisible();
    await expect.poll(() => total(feed), { timeout: 20_000 }).toBe(1000);
    return feed;
  }

  for (const tab of ["listed", "unlisted"] as const) {
    test(`${tab}: no nested scroller, and 1,000 assets stay within the DOM budget`, async ({ page }) => {
      const feed = await open(page, tab);
      await expect(page.getByTestId("wallet-feed-list").filter({ visible: true })).toHaveCSS("overflow-y", "visible");
      expect(await nestedScrollers(page)).toEqual([]);
      const doms: { page: number; feed: number }[] = [];
      const height = await page.evaluate(() => document.documentElement.scrollHeight);
      for (let y = 0; y < height; y += Math.round(height / 25)) {
        await page.evaluate(top => window.scrollTo(0, top), y);
        await page.waitForTimeout(120);
        doms.push(await elements(feed));
      }
      expect(await nestedScrollers(page)).toEqual([]);
      for (const scope of ["feed", "page"] as const) expect(Math.max(...doms.map(sample => sample[scope])), `${scope} DOM`).toBeLessThanOrEqual(2000);
      expect(Number(await feed.getAttribute("data-mounted"))).toBeLessThan(60);
      expect(await total(feed)).toBe(1000);
    });
  }

  test("the end of the list and the footer are reachable", async ({ page }) => {
    await open(page, "unlisted");
    await expect(async () => {
      await toBottom(page);
      await expect(page.locator("footer").last()).toBeInViewport({ timeout: 500 });
      await expect(page.getByText("You’ve reached the end of recorded assets.")).toBeInViewport({ timeout: 500 });
    }).toPass({ timeout: 20_000, intervals: [300] });
    await expect(page.getByTestId("wallet-load-more")).toHaveCount(0);
  });

  test("keyboard: skip link lands past the list, Tab walks through unmounted rows", async ({ page }) => {
    await open(page, "unlisted");
    await keyboardPath(page, 7);
  });

  // The tab is page state, not part of the address, so Back returns to the default (listed) tab.
  test("Back restores the scroll position to within a row", async ({ page }) => {
    const feed = await open(page, "listed");
    await backRestores(page, feed, '[data-testid="wallet-asset"]', 'a[href^="/asset/"][title]', /\/asset\//);
    expect(await total(feed)).toBe(1000);
  });
});

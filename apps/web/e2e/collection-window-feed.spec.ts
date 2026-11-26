import { test, expect, type Locator, type Page } from "@playwright/test";
import { collectionPath, openDesign } from "./design-lock";

// Collection assets and offers on the window feed (archived NFT-457), over the 1,500-row fixture desk.
test.setTimeout(180_000);

const policy = "e".repeat(52) + "0000";
const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43110)}`;
const PAGE = 48;

test.beforeEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/browse`, { data: { long: true } });
});
test.afterEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/browse`, { data: { large: false } });
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
});

const feedFor = (page: Page, kind: "asset" | "offer") => page.getByTestId(`${kind}-feed`).filter({ visible: true });
const total = async (feed: Locator) => Number(await feed.getAttribute("data-total"));
/** Elements in the whole document, and in the feed alone. */
const elements = (page: Page, feed: Locator) => feed.evaluate(node => ({ page: document.querySelectorAll("*").length, feed: node.querySelectorAll("*").length }));
const toBottom = (page: Page) => page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));

async function open(page: Page, kind: "asset" | "offer") {
  await openDesign(page, collectionPath(policy));
  if (kind === "offer") await page.getByRole("tab", { name: "Offers", exact: true }).click();
  const feed = feedFor(page, kind);
  await expect(feed).toBeVisible();
  await expect.poll(() => total(feed)).toBe(PAGE);
  return feed;
}

/** Any element in the main content that scrolls by itself would trap the wheel. */
async function nestedScrollers(page: Page) {
  return page.evaluate(() => [...document.querySelectorAll<HTMLElement>("main *")]
    .filter(node => {
      const style = getComputedStyle(node);
      return /(auto|scroll)/.test(style.overflowY) && node.scrollHeight > node.clientHeight + 1 && node.clientHeight > 0 && !node.closest("[role=dialog]");
    })
    .map(node => node.getAttribute("data-testid") ?? node.tagName));
}

for (const kind of ["asset", "offer"] as const) {
  test.describe(`${kind}s`, () => {
    test("no nested scroller, and 30 pages stay within the DOM budget", async ({ page }) => {
      const feed = await open(page, kind);
      const list = page.getByTestId(`${kind}-feed-list`);
      await expect(list).toHaveCSS("overflow-y", "visible");
      expect(await nestedScrollers(page)).toEqual([]);

      const doms: { page: number; feed: number }[] = [];
      const target = 30 * PAGE;
      for (let guard = 0; guard < 400 && (await total(feed)) < target; guard++) {
        await toBottom(page);
        const more = page.getByTestId(`${kind}-load-more`);
        if (await more.isVisible()) await more.click();
        await page.waitForTimeout(150);
        if ((await total(feed)) >= 8 * PAGE) doms.push(await elements(page, feed));
      }
      expect(await total(feed)).toBeGreaterThanOrEqual(target);
      expect(await nestedScrollers(page)).toEqual([]);
      // Flat: later pages cost no more DOM than earlier ones, and the whole stays inside a fixed budget.
      const median = (values: number[]) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];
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
      const feed = await open(page, kind);
      const more = page.getByTestId(`${kind}-load-more`);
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
      await open(page, kind);
      const skip = page.getByRole("link", { name: "Skip past list" });
      await skip.focus();
      await page.keyboard.press("Tab");
      const header = (await page.locator(".site-header").boundingBox())!;
      const clear = async () => {
        const box = (await page.locator(":focus").boundingBox())!;
        expect(box.y).toBeGreaterThanOrEqual(header.y + header.height - 1);
      };
      await clear();
      const seen = new Set<string>();
      for (let step = 0; step < 200; step++) {
        const row = await page.evaluate(() => (document.activeElement as HTMLElement | null)?.closest("[data-index]")?.getAttribute("data-index") ?? "");
        if (row) seen.add(row);
        await page.keyboard.press("Tab");
        await page.waitForTimeout(40);
      }
      expect(seen.size).toBeGreaterThan(kind === "asset" ? 7 : 20);
      await clear();
      await page.evaluate(() => window.scrollTo(0, 0));
      await skip.focus();
      await page.keyboard.press("Enter");
      await expect.poll(() => page.evaluate(() => document.activeElement?.id !== "" && !(document.activeElement as HTMLElement).closest("[role=feed]"))).toBe(true);
    });
  });
}

test("assets: Back restores the scroll position to within a row", async ({ page }) => {
  const feed = await open(page, "asset");
  for (let step = 0; step < 3; step++) {
    await toBottom(page);
    await page.waitForTimeout(700);
  }
  await page.evaluate(() => window.scrollBy(0, -1500));
  await page.waitForTimeout(500);
  const anchor = await page.evaluate(() => {
    const card = [...document.querySelectorAll<HTMLElement>('[data-testid="listing-card"]')].find(node => node.getBoundingClientRect().top > 160);
    const name = card && [...card.querySelectorAll("a[href^='/asset/']")].map(link => link.textContent!.trim()).find(text => text.startsWith("Scroll asset"));
    return card && name ? { name, top: card.getBoundingClientRect().top } : null;
  });
  expect(anchor).not.toBeNull();
  const rowHeight = await page.evaluate(() => document.querySelector<HTMLElement>('[data-testid="listing-card"]')!.getBoundingClientRect().height);
  await page.waitForTimeout(400);
  await page.getByRole("link", { name: anchor!.name, exact: true }).first().click();
  await expect(page).toHaveURL(/\/asset\//);
  await page.goBack();
  const card = page.getByTestId("listing-card").filter({ has: page.getByRole("link", { name: anchor!.name, exact: true }) });
  await expect(card).toBeVisible({ timeout: 15_000 });
  await expect.poll(async () => Math.abs((await card.boundingBox())!.y - anchor!.top), { timeout: 10_000 }).toBeLessThanOrEqual(rowHeight + 12);
  expect(await total(feed)).toBeGreaterThan(PAGE);
});

test("asset pages continue by the desk's keyset cursor, never by offset (#267)", async ({ page }) => {
  const pages: URL[] = [];
  page.on("request", request => {
    const url = new URL(request.url());
    if (url.pathname === `/collections/cardano/${policy}/desk` && url.searchParams.get("view") === "assets") pages.push(url);
  });
  const feed = await open(page, "asset");
  for (let step = 0; step < 3; step++) {
    await toBottom(page);
    await page.waitForTimeout(700);
  }
  await expect.poll(() => total(feed)).toBeGreaterThanOrEqual(PAGE * 3);
  expect(pages.length).toBeGreaterThanOrEqual(2);
  for (const url of pages) {
    expect(url.searchParams.has("offset")).toBe(false);
    expect(url.searchParams.get("cursor")).toMatch(/^k[0-9a-z]+$/);
  }
  // Each page continues where the previous one ended.
  expect(new Set(pages.map(url => url.searchParams.get("cursor"))).size).toBe(pages.length);
});

test("a new navigation to the collection starts at the top", async ({ page }) => {
  const feed = await open(page, "asset");
  await toBottom(page);
  await page.waitForTimeout(800);
  await page.goto("/protocol", { waitUntil: "domcontentloaded" });
  await page.goto(collectionPath(policy), { waitUntil: "domcontentloaded" });
  await expect(feed).toBeVisible();
  await expect.poll(() => total(feed)).toBe(PAGE);
  expect(await page.evaluate(() => scrollY)).toBeLessThan(50);
});

test("a failed page keeps its rows and offers Retry", async ({ page, request }) => {
  const feed = await open(page, "asset");
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [`/collections/cardano/${policy}/desk`] } });
  await expect(async () => {
    await toBottom(page);
    await expect(feed.getByRole("alert")).toContainText("could not be loaded", { timeout: 800 });
  }).toPass({ timeout: 20_000, intervals: [300] });
  expect(await total(feed)).toBe(PAGE);
  await expect(page.getByTestId("listing-card").first()).toBeVisible();
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
  await page.getByRole("button", { name: "Retry" }).click();
  await expect.poll(() => total(feed)).toBeGreaterThan(PAGE);
});

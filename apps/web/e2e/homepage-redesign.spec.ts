import { test, expect, type Page } from "@playwright/test";
import { POLICY_HERO, collectionPath, prepareDesign, waitForHomeDesks } from "./design-lock";

test.setTimeout(120_000);

const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43110)}`;
async function open(page: Page) {
  await page.goto("/", { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 60_000 });
  await waitForHomeDesks(page);
}
async function noOverflow(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
}
test.beforeEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
  await request.post(`${apiURL}/__fixture/activity`, { data: { mode: "history" } });
});
test.afterEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
  await request.post(`${apiURL}/__fixture/activity`, { data: { mode: "captured" } });
});

/** The server renders the first page for the address, so a feed reads its first page in the browser after the filters change. */
async function chooseJpg(page: Page) {
  await page.getByTestId("activity-venue").click();
  await page.getByRole("option", { name: "JPG Store", exact: true }).click();
}

const feedTotal = (page: Page) => page.getByTestId("activity-feed").getAttribute("data-total").then(Number);
const toBottom = (page: Page) => page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
/** Scrolls the page until the feed holds at least `count` rows, using the checkpoint button when it appears. */
async function loadTo(page: Page, count: number) {
  await expect(async () => {
    await toBottom(page);
    const more = page.getByTestId("activity-load-more");
    if (await more.isVisible()) await more.click();
    expect(await feedTotal(page)).toBeGreaterThanOrEqual(count);
  }).toPass({ timeout: 60_000, intervals: [250] });
}

test("all event cards remain historical and pagination reaches beyond 200", async ({ page }) => {
  const ids: string[] = [];
  await page.route("**/activity/page?*", async route => {
    const response = await route.fetch();
    const body = await response.json();
    for (const item of body.items) ids.push(item.id);
    await route.fulfill({ response, json: body });
  });
  await open(page);
  const host = page.getByTestId("home-activity-grid");
  const cards = host.getByTestId("activity-card");
  await expect.poll(() => feedTotal(page)).toBe(48);
  // The first page is read by the server and arrives in the HTML; the browser requests only the rest.
  const firstPage = await cards.evaluateAll(elements => elements.map(element => element.getAttribute("data-event-id") ?? ""));
  expect(firstPage.length).toBeGreaterThan(0);
  for (const label of ["Listed", "Sold", "Price updated", "Unlisted", "Offer placed", "Offer accepted", "Offer rejected", "Offer cancelled"]) {
    await expect(host.getByTestId("activity-card-kind").filter({ hasText: new RegExp(`^${label}$`) }).first()).toBeVisible();
  }
  await expect(cards.nth(2)).toContainText("123.456789");
  await expect(cards.nth(2)).toContainText("234.567891");
  await expect(cards.nth(4)).toHaveAttribute("href", collectionPath(POLICY_HERO));
  await expect(cards.nth(7).locator("img")).toBeVisible();
  await expect(host.getByRole("button", { name: /^buy$|add to cart/i })).toHaveCount(0);
  await loadTo(page, 245);
  await toBottom(page);
  await expect(host).toContainText("You’ve reached the end of recorded activity.");
  // Names are unique even where timestamps tie, so continuation must neither skip nor repeat.
  await expect.poll(() => new Set(ids).size).toBe(245 - 48);
  expect(ids).toHaveLength(245 - 48);
  expect(new Set([...firstPage, ...ids]).size).toBe(firstPage.length + ids.length);
  expect(ids).toContain("history-0243");
  // No rendered card repeats an event.
  const shown = await cards.evaluateAll(elements => elements.map(element => element.getAttribute("data-event-id")));
  expect(new Set(shown).size).toBe(shown.length);
});

test("initial and append errors offer keyboard retry without losing loaded history", async ({ page }) => {
  let initialFailure = true;
  let appendFailure = true;
  await page.route("**/activity/page?*", async route => {
    const cursor = new URL(route.request().url()).searchParams.get("cursor");
    if ((!cursor && initialFailure) || (cursor && appendFailure)) {
      await route.fulfill({ status: 503, json: { error: "Fixture outage" } });
    } else await route.continue();
  });
  await open(page);
  const host = page.getByTestId("home-activity-grid");
  await expect.poll(() => feedTotal(page)).toBe(48);
  await expect(host.getByRole("alert")).toHaveCount(0);
  await chooseJpg(page);
  await expect(host.getByRole("alert")).toContainText("Activity could not be loaded");
  initialFailure = false;
  await host.getByRole("button", { name: "Retry", exact: true }).focus();
  await page.keyboard.press("Enter");
  await expect.poll(() => feedTotal(page)).toBe(48);
  await toBottom(page);
  await expect(host.getByRole("alert")).toContainText("More activity could not be loaded");
  expect(await feedTotal(page)).toBe(48);
  appendFailure = false;
  await host.getByRole("button", { name: "Retry", exact: true }).click();
  await expect.poll(() => feedTotal(page)).toBe(96);
});

test("venue and shared chain changes reset activity while timeframe only changes rankings", async ({ page }) => {
  await open(page);
  const host = page.getByTestId("home-activity-grid");
  await expect.poll(() => feedTotal(page)).toBe(48);
  await loadTo(page, 96);
  await page.getByTestId("home-ranking-timeframe").getByRole("radio", { name: "7d" }).click();
  await expect(page.getByTestId("top-sold")).toContainText("last 7 days");
  await expect(page.getByTestId("collection-discovery")).toContainText("last 7 days");
  expect(await feedTotal(page)).toBeGreaterThanOrEqual(96);
  await host.getByTestId("activity-venue").click();
  await page.getByRole("option", { name: "JPG Store", exact: true }).click();
  await expect.poll(() => feedTotal(page)).toBe(48);
  await expect(page).toHaveURL(/[?&]venue=jpg/);
  await expect(host.getByTestId("venue-badge").filter({ hasNotText: "JPG Store" })).toHaveCount(0);
  await page.getByTestId("home-chain-filter-cardano").click();
  await expect(page).toHaveURL(/chain=cardano/);
  await expect.poll(() => feedTotal(page)).toBe(48);
  await expect(host.getByTestId("activity-card").first()).toContainText("History asset 1");
});

test("filters in the URL are applied on load", async ({ page }) => {
  await page.goto("/?chain=cardano&venue=aggro", { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 60_000 });
  const host = page.getByTestId("home-activity-grid");
  await expect(host.getByTestId("activity-card").first()).toBeVisible();
  await expect(host.getByTestId("venue-badge").filter({ hasNotText: "Aggro" })).toHaveCount(0);
  await expect(page.getByTestId("home-chain-filter-cardano")).toBeChecked();
});

test("automatic page loading follows normal page scroll", async ({ page }) => {
  await open(page);
  await expect.poll(() => feedTotal(page)).toBe(48);
  await toBottom(page);
  await expect.poll(() => feedTotal(page)).toBeGreaterThan(48);
});

test("the first rows are in the server's HTML, and a changed filter exposes skeletons until its first page arrives", async ({ page, request }) => {
  const html = await (await request.get("/")).text();
  expect(html).toContain('role="feed"');
  expect(html).toContain('data-testid="activity-card"');
  expect(html).not.toContain("Loading activity");
  let release!: () => void;
  const ready = new Promise<void>(resolve => { release = resolve; });
  await page.route("**/activity/page?*", async route => { await ready; await route.continue(); });
  await open(page);
  await expect.poll(() => feedTotal(page)).toBe(48);
  const host = page.getByTestId("home-activity-grid");
  await chooseJpg(page);
  await expect(host.getByRole("status", { name: "Loading activity", exact: true })).toBeVisible();
  await expect(host.getByTestId("activity-card")).toHaveCount(0);
  release();
  await expect.poll(() => feedTotal(page)).toBe(48);
});

test("empty activity does not imply an API outage", async ({ page, request }) => {
  await request.post(`${apiURL}/__fixture/activity`, { data: { mode: "empty" } });
  await open(page);
  const host = page.getByTestId("home-activity-grid");
  await expect(host).toContainText(/no recorded|no activity/i);
  await expect(host.getByRole("alert")).toHaveCount(0);
  await expect(host.getByTestId("activity-card")).toHaveCount(0);
});

for (const [width, columns] of [[320, 2], [639, 2], [640, 3], [1023, 3], [1024, 4], [1440, 4]]) {
  for (const theme of ["light", "dark"] as const) test(`homepage ${theme} at ${width}px has ${columns} activity columns and manual carousel`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await prepareDesign(page, theme);
    const errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    const feedRequests: string[] = [];
    page.on("request", request => {
      if (/\/(listings|sales)\/page(?:\?|$)/.test(request.url())) feedRequests.push(request.url());
    });
    await open(page);
    await expect(page.getByRole("heading", { name: "Live listings", exact: true })).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Recent sales", exact: true })).toHaveCount(0);
    await expect(page.getByTestId("live-listings")).toHaveCount(0);
    await expect(page.getByTestId("recent-sales")).toHaveCount(0);
    const host = page.getByTestId("home-activity-grid");
    expect(await page.getByTestId("home-market").evaluate(element =>
      element.nextElementSibling?.getAttribute("data-testid"),
    )).toBe("home-activity-grid");
    const cards = host.getByTestId("activity-card");
    await expect.poll(() => feedTotal(page)).toBe(48);
    await expect(cards.first()).toBeVisible();
    const boxes = await cards.evaluateAll(elements => elements.slice(0, 4).map(element => ({ top: element.getBoundingClientRect().top, left: element.getBoundingClientRect().left })));
    expect(boxes.filter(box => Math.abs(box.top - boxes[0].top) < 2)).toHaveLength(columns);
    await noOverflow(page);
    const carousel = page.getByTestId("top-sold-carousel");
    await expect(page.getByTestId("top-sold").getByRole("radio", { name: "List" })).toHaveCount(0);
    for (const control of await page.getByTestId("top-sold").getByRole("button", { name: /previous|next/i }).all()) {
      const box = (await control.boundingBox())!;
      expect(box.width).toBeGreaterThanOrEqual(44);
      expect(box.height).toBeGreaterThanOrEqual(44);
    }
    await carousel.focus();
    const before = await carousel.evaluate(element => element.scrollLeft);
    await page.keyboard.press("ArrowRight");
    await expect.poll(() => carousel.evaluate(element => element.scrollLeft)).toBeGreaterThan(before);
    await expect(page.getByTestId("top-sold-position")).toContainText("of 10");
    await carousel.evaluate(element => element.scrollTo({ left: element.scrollWidth, behavior: "instant" }));
    await expect(page.getByTestId("top-sold").getByRole("button", { name: /next/i })).toBeDisabled();
    if (width === 320 || width === 1440) {
      await carousel.evaluate(element => { element.scrollTo({ left: 0, behavior: "instant" }); element.blur(); });
      await expect(page.getByTestId("top-sold-position")).toHaveText(/^1–/);
      await page.setViewportSize({ width, height: 1800 });
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.screenshot({ path: test.info().outputPath(`homepage-overview-${theme}-${width}.png`), animations: "disabled" });
    }
    await page.screenshot({ path: test.info().outputPath(`homepage-${theme}-${width}.png`), fullPage: true, animations: "disabled" });
    expect(feedRequests).toEqual([]);
    expect(errors).toEqual([]);
  });
}

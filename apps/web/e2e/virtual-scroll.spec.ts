import { test, expect, type Locator, type Page } from "@playwright/test";
import { collectionPath, openDesign, SEED_SELLER_STAKE } from "./design-lock";

const policy = "e".repeat(52) + "0000";
const apiURL = `http://127.0.0.1:${process.env.PLAYWRIGHT_API_PORT ?? 43110}`;

test.beforeEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/browse`, { data: { large: true } });
});
test.afterEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/browse`, { data: { large: false } });
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
});

async function openLargeCollections(page: Page) {
  const grid = page.getByTestId("collection-feed");
  // Production keeps collection reads for 30 seconds. A previous spec may
  // have warmed the small catalog, so observe revalidation after switching
  // the fixture rather than bypassing the app cache or accepting stale rows.
  await expect(async () => {
    await openDesign(page, "/collections");
    await expect(grid).toHaveAttribute("data-total", "48", { timeout: 1000 });
  }).toPass({ timeout: 40_000, intervals: [1000] });
  return grid;
}

const toBottom = (page: Page) => page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));

async function stableGeometry(scroller: Locator) {
  const samples = await scroller.evaluate(async (el) => {
    const frames: { height: number; body: number }[] = [];
    for (let frame = 0; frame < 60; frame++) {
      await new Promise(requestAnimationFrame);
      frames.push({
        height: el.clientHeight,
        body: document.body.scrollHeight,
      });
    }
    return frames;
  });
  for (const key of ["height", "body"] as const) {
    const values = samples.map((sample) => sample[key]);
    expect(Math.max(...values) - Math.min(...values)).toBeLessThanOrEqual(1);
  }
}

async function noOverflow(page: Page, scroller: Locator) {
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(await page.evaluate(() => window.innerWidth));
  expect(
    await scroller.evaluate((el) => el.scrollWidth - el.clientWidth),
  ).toBeLessThanOrEqual(1);
  // A breakpoint changes card widths before ResizeObserver updates measured row
  // offsets. Check the settled geometry, while still failing persistent overlap.
  await expect
    .poll(
      () =>
        scroller.locator(":scope > div > [data-index]").evaluateAll((rows) => {
          const boxes = rows
            .map((row) => row.getBoundingClientRect())
            .sort((a, b) => a.top - b.top);
          return boxes
            .slice(1)
            .some((box, index) => box.top < boxes[index].bottom - 1);
        }),
      { timeout: 1000 },
    )
    .toBe(false);
}

/** The window feed has no scroll box: the page must fit its width and the mounted rows must not overlap. */
async function feedFits(page: Page, list: Locator) {
  const culprit = await page.evaluate(() => Array.from(document.body.querySelectorAll("*")).filter(element => element.getBoundingClientRect().right > innerWidth + 1).slice(-1).map(element => `${element.tagName.toLowerCase()}.${String(element.className)} ${element.textContent?.trim().slice(0, 40)}`).join(""));
  expect(await page.evaluate(() => document.documentElement.scrollWidth), culprit).toBeLessThanOrEqual(await page.evaluate(() => window.innerWidth));
  await expect(list).toHaveCSS("overflow-y", "visible");
  await expect.poll(() => list.locator(":scope > [data-index]").evaluateAll(rows => {
    const boxes = rows.map(row => row.getBoundingClientRect()).sort((a, b) => a.top - b.top);
    return boxes.slice(1).some((box, index) => box.top < boxes[index].bottom - 1);
  }), { timeout: 2000 }).toBe(false);
}

/** The last rows sit above the end block and footer: walk up from the page bottom until one mounts. */
async function expectInReach(page: Page, row: Locator) {
  await expect(async () => {
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    for (let step = 0; step < 6 && !(await row.isVisible()); step++) {
      await page.evaluate(() => window.scrollBy(0, -400));
      await page.waitForTimeout(100);
    }
    await expect(row).toBeVisible({ timeout: 500 });
  }).toPass({ timeout: 15_000, intervals: [200] });
}

/** Scroll the window to the end of the feed until it holds `count` rows. */
async function pageTo(page: Page, feed: Locator, count: number) {
  await expect(async () => {
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await expect(feed).toHaveAttribute("data-total", String(count), { timeout: 1000 });
  }).toPass({ timeout: 30_000, intervals: [300] });
}

test("collections feed settles across breakpoints, search recovery, and scrolling", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  test.setTimeout(90_000);
  const grid = await openLargeCollections(page);
  const list = page.getByTestId("collection-feed-list");
  await expect(page.getByRole("navigation", { name: "Collections pages" })).toHaveCount(0);
  await expect(grid).toHaveAttribute("data-total", "48");

  for (const width of [320, 639, 640, 768, 1023, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await feedFits(page, list);
    expect(Number(await grid.getAttribute("data-mounted"))).toBeLessThan(48);
  }

  await pageTo(page, grid, 96);
  await pageTo(page, grid, 144);
  await pageTo(page, grid, 192);
  await pageTo(page, grid, 220);
  await expectInReach(page, grid.getByRole("heading", { name: "Scroll collection 219", exact: true }));
  expect(Number(await grid.getAttribute("data-mounted"))).toBeLessThan(40);
  await feedFits(page, list);

  const search = page.getByPlaceholder("Search collections", { exact: true });
  await search.fill("no-such-collection");
  await expect(page.getByText("No collections match.")).toBeVisible();
  await page.setViewportSize({ width: 640, height: 720 });
  await search.fill("");
  await expect(grid).toHaveAttribute("data-total", "48");
  await feedFits(page, list);
  // A new query starts at the top of its own list.
  expect(await page.evaluate(() => scrollY)).toBeLessThan(2000);

  // The fixed leaderboard keeps the catalog stable as its range changes.
  const desk = page.getByTestId("top-collections");
  await expect(desk.getByRole("radiogroup", { name: "View", exact: true })).toHaveCount(0);
  await expect(page.getByTestId("top-collections-carousel")).toHaveCount(0);
  for (const [range, description] of [["7d", "last 7 days"], ["24h", "last 24 hours"]]) {
    await desk.getByTestId("top-collections-filters-open").click();
    const filters = page.getByTestId("top-collections-filters-drawer");
    await filters.getByRole("radio", { name: range, exact: true }).click();
    await filters.getByRole("button", { name: "Done", exact: true }).click();
    await expect(desk).toContainText(description);
    await expect(desk.getByTestId("top-collections-list")).toBeVisible();
    await expect(grid).toHaveAttribute("data-total", "48");
    await feedFits(page, list);
  }
  expect(errors).toEqual([]);
});

test("collection assets, offers, and activity keep stable virtual windows", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await openDesign(page, collectionPath(policy));
  await expect(
    page.getByRole("navigation", { name: "Collection pages" }),
  ).toHaveCount(0);
  const grid = page.getByTestId("asset-feed");
  const gridList = page.getByTestId("asset-feed-list");
  await expect(grid).toHaveAttribute("data-total", "48");
  for (const width of [320, 768, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await feedFits(page, gridList);
  }
  await pageTo(page, grid, 96);
  await pageTo(page, grid, 125);
  await expectInReach(page, grid.getByText("Scroll asset 124", { exact: true }));
  expect(Number(await grid.getAttribute("data-mounted"))).toBeLessThan(40);
  await feedFits(page, gridList);
  await page.getByRole("tab", { name: "Offers", exact: true }).click();
  const list = page.getByTestId("offer-feed");
  const listRows = page.getByTestId("offer-feed-list");
  await expect(list).toHaveAttribute("data-total", "48");
  expect(Number(await list.getAttribute("data-mounted"))).toBeLessThan(50);
  await pageTo(page, list, 96);
  await pageTo(page, list, 125);
  await expectInReach(page, listRows.locator('[data-index="124"]'));
  await feedFits(page, listRows);
  await page.setViewportSize({ width: 320, height: 720 });
  await feedFits(page, listRows);

  await page.goto("/");
  await page.getByRole("button", { name: "Menu", exact: true }).click();
  await page.getByTestId("site-menu").getByTestId("activity-toggle").click();
  const activity = page
    .getByTestId("activity-drawer")
    .getByTestId("activity-feed-scroller");
  await expect(activity.getByTestId("activity-row").first()).toBeVisible();
  await stableGeometry(activity);
  await noOverflow(page, activity);
  expect(errors).toEqual([]);
});

test("collection queries and policy/sort controls find results outside the initial batch", async ({ page }) => {
  const grid = await openLargeCollections(page);
  const search = page.getByPlaceholder("Search collections", { exact: true });
  await expect(grid).toHaveAttribute("data-total", "48");
  await search.fill("Scroll collection 219");
  await expect(grid).toHaveAttribute("data-total", "1");
  await expect(
    grid.getByRole("heading", { name: "Scroll collection 219", exact: true }),
  ).toBeVisible();
  // The filters live in the address, replaced rather than pushed.
  await expect.poll(() => new URL(page.url()).searchParams.get("q")).toBe("Scroll collection 219");
  await search.fill("");
  await expect.poll(() => new URL(page.url()).search).toBe("");
  await page.getByTestId("collection-filters-open").click();
  await page.getByTestId("collection-policy-filter").click();
  await page.getByRole("option", { name: "Open", exact: true }).click();
  await page.getByRole("button", { name: "Close drawer" }).click();
  await expect(grid).toHaveAttribute("data-total", "20");
  await expect(
    grid.getByRole("heading", { name: "Scroll collection 200", exact: true }),
  ).toBeVisible();
  expect(new URL(page.url()).searchParams.get("policy")).toBe("open");
  await page.getByTestId("collection-filters-open").click();
  await page.getByTestId("collection-sort").click();
  await page.getByRole("option", { name: "Name", exact: true }).click();
  await page.getByRole("button", { name: "Close drawer" }).click();
  await expect(
    grid.getByRole("heading", { name: "Scroll collection 219", exact: true }),
  ).toBeVisible();
  await page.reload();
  await expect(page.getByTestId("collection-feed")).toHaveAttribute("data-total", "20");
  await page.getByTestId("collection-filters-open").click();
  await expect(page.getByTestId("collection-sort")).toHaveAttribute("data-value", "title");
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await page.getByRole("button", { name: "Close drawer" }).click();
  await expect(grid).toHaveAttribute("data-total", "48");
  await expect(
    grid.getByRole("heading", { name: "Scroll collection 000", exact: true }),
  ).toBeVisible();
});

test("asset query, global traits, sorting and offer venue span every batch", async ({
  page,
}) => {
  await openDesign(page, collectionPath(policy));
  const grid = page.getByTestId("asset-feed");
  const search = page.getByPlaceholder("Search assets", { exact: true });
  await search.fill("Scroll asset 124");
  await expect(grid).toHaveAttribute("data-total", "1");
  await expect(
    grid.getByText("Scroll asset 124", { exact: true }),
  ).toBeVisible();
  await search.fill("");
  await page.getByTestId("asset-filters-open").click();
  await page.getByTestId("asset-trait-Rank").click();
  await page.getByRole("option", { name: "Rare", exact: true }).click();
  await page.getByRole("button", { name: "Close drawer" }).click();
  await expect(grid).toHaveAttribute("data-total", "25");
  await expect(
    grid.getByText("Scroll asset 100", { exact: true }),
  ).toBeVisible();
  await page.getByTestId("asset-filters-open").click();
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await page
    .getByTestId("asset-sort-dir")
    .getByRole("radio", { name: "Desc", exact: true })
    .click();
  await page.getByRole("button", { name: "Close drawer" }).click();
  await expect(
    grid.getByText("Scroll asset 124", { exact: true }),
  ).toBeVisible();
  await page.getByRole("tab", { name: "Offers", exact: true }).click();
  await page.getByTestId("collection-venue-filters-open").click();
  await page.getByTestId("venue-filter").click();
  await page.getByRole("option", { name: "Tokhun", exact: true }).click();
  await page.getByRole("button", { name: "Close drawer" }).click();
  await expect(page.getByTestId("offer-feed")).toHaveAttribute(
    "data-total",
    "25",
  );
  await feedFits(page, page.getByTestId("offer-feed-list"));
});

test("failed continuation and failed global search offer retry without false empty results", async ({
  page,
  request,
}) => {
  await openDesign(page, "/collections");
  const feed = page.getByTestId("collection-feed");
  await expect(feed).toHaveAttribute("data-total", "48");
  await request.post(`${apiURL}/__fixture/failures`, {
    data: { paths: ["/collections"] },
  });
  await expect(async () => {
    await toBottom(page);
    await expect(
      page.getByRole("alert").filter({ hasText: "More results could not be loaded." }),
    ).toBeVisible({ timeout: 800 });
  }).toPass({ timeout: 20_000, intervals: [300] });
  await expect(feed).toHaveAttribute("data-total", "48");
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
  await page.getByRole("button", { name: "Retry", exact: true }).click();
  await expect.poll(async () => Number(await feed.getAttribute("data-total"))).toBeGreaterThan(48);
  await request.post(`${apiURL}/__fixture/failures`, {
    data: { paths: ["/collections"] },
  });
  await page
    .getByPlaceholder("Search collections", { exact: true })
    .fill("219");
  await expect(
    page.getByRole("alert").filter({ hasText: "Results could not be loaded." }),
  ).toBeVisible();
  await expect(page.getByText("No collections match.")).toHaveCount(0);
  await expect(page.getByTestId("collection-feed-list")).toHaveCount(0);
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
  await page.getByRole("button", { name: "Retry", exact: true }).click();
  await expect(
    feed.getByRole("heading", { name: "Scroll collection 219", exact: true }),
  ).toBeVisible();
});

test("the all-collections and wallet grids scroll with the page, at every width", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  for (const [path, feedId] of [
    ["/collections", "collection-feed"],
    [`/wallet/cardano/${SEED_SELLER_STAKE}`, "wallet-feed"],
  ]) {
    await openDesign(page, path);
    const feed = page.getByTestId(feedId).filter({ visible: true });
    await expect(feed).toHaveCount(1);
    await expect(page.getByTestId("virtual-grid")).toHaveCount(0);
    const list = page.getByTestId(`${feedId}-list`).filter({ visible: true });
    for (const viewport of [
      { width: 320, height: 720 },
      { width: 768, height: 900 },
      { width: 1440, height: 900 },
      { width: 1440, height: 480 },
      { width: 1440, height: 1600 },
    ]) {
      await page.setViewportSize(viewport);
      await feedFits(page, list);
      // No nested scroll box: the list takes the height of its rows and the window scrolls.
      expect(await list.evaluate((el) => el.clientHeight)).toBeGreaterThan(0);
    }
    if (path.startsWith("/wallet/")) {
      await page.getByRole("tab", { name: /unlisted/i }).click();
      await expect(page.getByText("Held", { exact: true })).toBeVisible();
      await page.setViewportSize({ width: 320, height: 720 });
      await feedFits(page, page.getByTestId("wallet-feed-list").filter({ visible: true }));
    }
  }
  expect(errors).toEqual([]);
});

test("homepage activity uses normal page scrolling at short and tall sizes", async ({ page }) => {
  await openDesign(page, "/");
  const host = page.getByTestId("home-activity-grid");
  const grid = host.getByTestId("activity-feed-list");
  await expect(host.getByTestId("activity-card").first()).toBeVisible();
  for (const viewport of [
    { width: 320, height: 720 }, { width: 768, height: 900 },
    { width: 1440, height: 900 }, { width: 1440, height: 480 },
    { width: 1440, height: 1600 },
  ]) {
    await page.setViewportSize(viewport);
    await expect(grid).toHaveCount(1);
    await expect(host.getByTestId("virtual-list")).toHaveCount(0);
    // No nested scroll box: the list takes the height of all its rows and the window scrolls.
    await expect(grid).toHaveCSS("overflow-y", "visible");
    expect(await grid.evaluate(el => el.clientHeight)).toBeGreaterThan(viewport.height);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(viewport.width);
    expect(await grid.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    // Absolutely positioned rows must not overlap once measured.
    await expect.poll(() => grid.locator(":scope > [data-index]").evaluateAll(rows => {
      const boxes = rows.map(row => row.getBoundingClientRect()).sort((a, b) => a.top - b.top);
      return boxes.slice(1).some((box, index) => box.top < boxes[index].bottom - 1);
    }), { timeout: 1000 }).toBe(false);
    await host.getByTestId("activity-card").first().focus();
    await page.keyboard.press("End");
    await expect.poll(() => page.evaluate(() => scrollY)).toBeGreaterThan(0);
  }
});

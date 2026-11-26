import { test, expect, type Page } from "@playwright/test";
import { waitForHomeDesks } from "./design-lock";

// Window feed (archived NFT-451) on the homepage activity list, over the 1,500-row fixture.
test.setTimeout(180_000);

const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43110)}`;
const PAGE = 48;

test.beforeEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/activity`, { data: { mode: "long" } });
});
test.afterEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/activity`, { data: { mode: "captured" } });
});

async function open(page: Page) {
  await page.goto("/", { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 60_000 });
  await waitForHomeDesks(page);
  await expect(page.getByTestId("activity-card").first()).toBeVisible();
}

const feed = (page: Page) => page.getByTestId("activity-feed");
const total = async (page: Page) => Number(await feed(page).getAttribute("data-total"));
// One read for both numbers: the count only means something together with where the window was.
const elements = (page: Page) => page.evaluate(() => {
  // The window renders rows around the viewport and the list ends below its last row, so a window at the end shows
  // fewer rows than one still part-way up (a page that landed since the last scroll, or a render that has not caught
  // up with the scroll). Only like positions compare: scrolled to the bottom with the list's last row rendered.
  const total = Number(document.querySelector('[data-testid="activity-feed"]')?.getAttribute("data-total"));
  const rows = [...document.querySelectorAll('[data-testid="activity-feed-list"] > [data-index]')];
  const columns = rows[0] ? getComputedStyle(rows[0]).gridTemplateColumns.split(" ").length : 0;
  const lastRendered = Math.max(-1, ...rows.map(row => Number(row.getAttribute("data-index"))));
  return {
    count: document.querySelectorAll("*").length,
    atEnd: window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 2
      && columns > 0 && lastRendered === Math.ceil(total / columns) - 1,
  };
});

test("30 pages stay within the DOM, memory and request budgets", async ({ page }) => {
  // Request timing comes from the page's own clock: it is exact, where test-runner events jitter.
  await page.addInitScript(() => {
    performance.setResourceTimingBufferSize(2000);
    (window as unknown as { __clicks: number[] }).__clicks = [];
  });
  await open(page);
  const samples: { pages: number; dom: number; atEnd: boolean; resident: number }[] = [];
  const target = 30 * PAGE;
  for (let guard = 0; guard < 400 && (await total(page)) < target; guard++) {
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    const more = page.getByTestId("activity-load-more");
    if (await more.isVisible()) {
      await page.evaluate(() => (window as unknown as { __clicks: number[] }).__clicks.push(performance.now()));
      await more.click();
    }
    await page.waitForTimeout(150);
    const pages = Math.round((await total(page)) / PAGE);
    const { count, atEnd } = await elements(page);
    samples.push({ pages, dom: count, atEnd, resident: Number(await feed(page).getAttribute("data-resident-pages")) });
  }
  expect(await total(page)).toBeGreaterThanOrEqual(target);

  const settled = samples.filter(sample => sample.pages >= 8);
  // The absolute budget holds wherever the viewport is. Flatness (no growth with the pages loaded) is compared among
  // samples taken at the end of the list, where the rendered rows are the same however long the list is.
  expect(Math.max(...settled.map(sample => sample.dom))).toBeLessThanOrEqual(1800);
  const doms = settled.filter(sample => sample.atEnd).map(sample => sample.dom).sort((a, b) => a - b);
  expect(doms.length).toBeGreaterThanOrEqual(10);
  const median = doms[Math.floor(doms.length / 2)];
  expect(Math.max(...doms)).toBeLessThanOrEqual(median * 1.1);
  expect(Math.min(...doms)).toBeGreaterThanOrEqual(median * 0.9);
  expect(Math.max(...samples.map(sample => sample.resident * PAGE))).toBeLessThanOrEqual(960);

  // One request in flight, and auto-loads at least 400 ms apart (a checkpoint click is the user's own).
  const { requests, clicks } = await page.evaluate(() => ({
    requests: performance.getEntriesByType("resource").filter(entry => /\/activity\/page\?/.test(entry.name) && entry.name.includes("cursor="))
      .map(entry => ({ start: entry.startTime, end: entry.responseEnd })).sort((a, b) => a.start - b.start),
    clicks: (window as unknown as { __clicks: number[] }).__clicks,
  }));
  expect(requests.length).toBeGreaterThanOrEqual(29);
  for (let index = 1; index < requests.length; index++) {
    expect(requests[index].start).toBeGreaterThanOrEqual(requests[index - 1].end - 1);
    const afterClick = clicks.some(at => requests[index].start >= at && requests[index].start - at < 300);
    // The feed spaces its loads by 400 ms when it decides to load; this is when the browser sent each request, which
    // under load can be tens of ms after the decision, so two starts can land nearer than 400. Without the limit
    // they follow each other as fast as a request completes.
    if (!afterClick) expect(requests[index].start - requests[index - 1].start).toBeGreaterThanOrEqual(350);
  }
});

test("the footer is reachable at the first checkpoint", async ({ page }) => {
  await open(page);
  const more = page.getByTestId("activity-load-more");
  await expect(async () => {
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await expect(more).toBeVisible({ timeout: 800 });
  }).toPass({ timeout: 30_000, intervals: [300] });
  expect(await total(page)).toBe(6 * PAGE);
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  await expect(page.locator("footer").last()).toBeInViewport();
  await expect(more).toBeInViewport();
  const before = await total(page);
  await page.waitForTimeout(1200);
  expect(await total(page)).toBe(before);
  await more.click();
  await expect.poll(() => total(page)).toBeGreaterThan(before);
});

test("Back restores the scroll position to within a row", async ({ page }) => {
  await open(page);
  for (let step = 0; step < 4; step++) {
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await page.waitForTimeout(700);
  }
  await page.evaluate(() => window.scrollBy(0, -1800));
  await page.waitForTimeout(500);
  const anchor = await page.evaluate(() => {
    const card = [...document.querySelectorAll<HTMLElement>('[data-testid="activity-card"]')].find(node => node.getBoundingClientRect().top > 160);
    return card ? { id: card.dataset.eventId!, top: card.getBoundingClientRect().top } : null;
  });
  expect(anchor).not.toBeNull();
  const rowHeight = await page.evaluate(() => document.querySelector<HTMLElement>('[data-testid="activity-card"]')!.getBoundingClientRect().height);
  await page.waitForTimeout(400);
  await page.locator(`[data-event-id="${anchor!.id}"]`).click();
  await expect(page).not.toHaveURL(/\/$/);
  await page.goBack();
  const card = page.locator(`[data-event-id="${anchor!.id}"]`);
  await expect(card).toBeVisible({ timeout: 15_000 });
  await expect.poll(async () => Math.abs((await card.boundingBox())!.y - anchor!.top), { timeout: 10_000 }).toBeLessThanOrEqual(rowHeight + 12);
  expect(await total(page)).toBeGreaterThan(PAGE);
});

test("a new navigation to the homepage starts at the top", async ({ page }) => {
  await open(page);
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  await page.waitForTimeout(800);
  await page.goto("/protocol", { waitUntil: "domcontentloaded" });
  await page.goto("/", { waitUntil: "domcontentloaded" });
  await expect(page.getByTestId("activity-card").first()).toBeVisible();
  expect(await total(page)).toBe(PAGE);
  expect(await page.evaluate(() => scrollY)).toBeLessThan(50);
});

test("keyboard: skip link, row-to-row Tab and checkpoint button stay clear of the sticky header", async ({ page }) => {
  await open(page);
  const skip = page.getByRole("link", { name: "Skip past list" });
  await skip.focus();
  await expect(skip).toBeFocused();
  // Tabbing forward from the link enters the first card; the header never covers it.
  await page.keyboard.press("Tab");
  const header = (await page.locator(".site-header").boundingBox())!;
  const clear = async () => {
    const box = (await page.locator(":focus").boundingBox())!;
    expect(box.y).toBeGreaterThanOrEqual(header.y + header.height - 1);
  };
  await clear();
  // Tab across more cards than are mounted: focus keeps advancing through new rows.
  const seen = new Set<string>();
  for (let step = 0; step < 60; step++) {
    const id = await page.evaluate(() => (document.activeElement as HTMLElement | null)?.closest<HTMLElement>("[data-event-id]")?.dataset.eventId ?? "");
    if (id) seen.add(id);
    await page.keyboard.press("Tab");
    await page.waitForTimeout(40);
  }
  expect(seen.size).toBeGreaterThan(20);
  await clear();
  // Activating the skip link lands on the end block, where the checkpoint button follows.
  await page.evaluate(() => window.scrollTo(0, 0));
  await skip.focus();
  await page.keyboard.press("Enter");
  await expect.poll(() => page.evaluate(() => document.activeElement?.id !== "" && !(document.activeElement as HTMLElement).closest("[role=feed]"))).toBe(true);
});

test("reduced motion never smooth-scrolls", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await open(page);
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).scrollBehavior)).toBe("auto");
});

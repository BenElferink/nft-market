import { test, expect, type Locator, type Page } from "@playwright/test";
import { collectionPath, openDesign } from "./design-lock";

const cursor = "d".repeat(56);
const policy = "e".repeat(52) + "0000";

async function stableGeometry(scroller: Locator) {
  const samples = await scroller.evaluate(async (el) => {
    const frames: { height: number; body: number }[] = [];
    for (let frame = 0; frame < 60; frame++) {
      await new Promise(requestAnimationFrame);
      frames.push({ height: el.clientHeight, body: document.body.scrollHeight });
    }
    return frames;
  });
  for (const key of ["height", "body"] as const) {
    const values = samples.map((sample) => sample[key]);
    expect(Math.max(...values) - Math.min(...values)).toBeLessThanOrEqual(1);
  }
}

async function noOverflow(page: Page, scroller: Locator) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
    await page.evaluate(() => window.innerWidth),
  );
  expect(await scroller.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
  const overlaps = await scroller.locator(":scope > div > [data-index]").evaluateAll((rows) => {
    const boxes = rows.map((row) => row.getBoundingClientRect()).sort((a, b) => a.top - b.top);
    return boxes.slice(1).some((box, index) => box.top < boxes[index].bottom - 1);
  });
  expect(overlaps).toBe(false);
}

test("collections fill height settles across breakpoints, search recovery, and scrolling", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await openDesign(page, `/collections?after=${cursor}`);
  const grid = page.getByTestId("all-collections").getByTestId("virtual-grid");
  await expect(grid).toHaveAttribute("data-total", "100");

  for (const width of [320, 639, 640, 768, 1023, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await expect.poll(() => grid.evaluate((el) => el.clientHeight)).toBeLessThanOrEqual(900);
    await stableGeometry(grid);
    await noOverflow(page, grid);
    expect(Number(await grid.getAttribute("data-mounted"))).toBeLessThan(100);
  }

  await grid.locator("a").first().press("PageDown");
  await expect.poll(() => grid.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
  await grid.evaluate((el) => { el.scrollTop = el.scrollHeight; });
  await expect(grid.getByRole("heading", { name: "Scroll collection 099", exact: true })).toBeVisible();
  await stableGeometry(grid);
  await noOverflow(page, grid);

  const search = page.getByPlaceholder("Search collections", { exact: true });
  await search.fill("no-such-collection");
  await expect(page.getByText("No collections match.")).toBeVisible();
  await page.setViewportSize({ width: 640, height: 720 });
  await search.fill("");
  await expect(grid).toHaveAttribute("data-total", "100");
  await stableGeometry(grid);
  await noOverflow(page, grid);
  // TanStack restores the previous offset on remount. Ensure that window is
  // populated and actually intersects the scroller rather than requiring a reset.
  expect(await grid.evaluate((el) => {
    const frame = el.getBoundingClientRect();
    return Array.from(el.querySelectorAll("[data-index]")).some((row) => {
      const box = row.getBoundingClientRect();
      return box.top < frame.bottom && box.bottom > frame.top;
    });
  })).toBe(true);

  // The top desk can change height after hydration or switching view modes.
  await page.getByRole("radio", { name: "List", exact: true }).click();
  await stableGeometry(grid);
  await page.getByRole("radio", { name: "Carousel", exact: true }).click();
  await stableGeometry(grid);
  expect(errors).toEqual([]);
});

test("collection assets, offers, and activity keep stable virtual windows", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await openDesign(page, collectionPath(policy));
  const grid = page.getByTestId("virtual-grid");
  await expect(grid).toHaveAttribute("data-total", "50");
  for (const width of [320, 768, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await stableGeometry(grid);
    await noOverflow(page, grid);
  }
  await grid.evaluate((el) => { el.scrollTop = el.scrollHeight; });
  await expect(grid.getByText("Scroll asset 049", { exact: true })).toBeVisible();
  await noOverflow(page, grid);
  await page.getByRole("tab", { name: "Offers", exact: true }).click();
  const list = page.getByTestId("virtual-list");
  await expect(list).toHaveAttribute("data-total", "50");
  expect(Number(await list.getAttribute("data-mounted"))).toBeLessThan(50);
  await list.evaluate((el) => { el.scrollTop = el.scrollHeight; });
  await expect(list.locator('[data-index="49"]')).toBeVisible();
  await stableGeometry(list);
  await noOverflow(page, list);
  await page.setViewportSize({ width: 320, height: 720 });
  await noOverflow(page, list);

  await page.goto("/");
  await page.getByRole("button", { name: "Menu", exact: true }).click();
  await page.getByTestId("site-menu").getByTestId("activity-toggle").click();
  const activity = page.getByTestId("activity-drawer").getByTestId("activity-feed-scroller");
  await expect(activity.getByTestId("activity-row").first()).toBeVisible();
  await stableGeometry(activity);
  await noOverflow(page, activity);
  expect(errors).toEqual([]);
});

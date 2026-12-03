import { test, expect, type Locator, type Page } from "@playwright/test";
import { openDesign, waitForHomeDesks } from "./design-lock";

async function assertLeaderboard(list: Locator, width: number) {
  await expect(list).toBeVisible();
  await expect(list).toHaveClass(/collection-leaderboard/);
  const rows = list.getByTestId("collection-row");
  await expect(rows.first()).toBeVisible();
  const records = await rows.evaluateAll(elements => elements.map((element, index) => {
    const rank = element.querySelector(`[aria-label="Rank ${index + 1}"]`);
    const box = element.getBoundingClientRect();
    const volume = element.querySelector(".collection-volume")!;
    return {
      href: element.getAttribute("href"), title: element.querySelector('[data-testid="collection-row-title"]')?.textContent,
      text: element.textContent, rank: rank?.textContent,
      width: box.width, overflow: element.scrollWidth - element.clientWidth,
      share: Number.parseFloat((element as HTMLElement).style.getPropertyValue("--volume-share")),
      volumeWidth: Number.parseFloat(getComputedStyle(element, "::after").width),
      volumeText: volume.textContent,
    };
  }));
  expect(records.length).toBeGreaterThan(0);
  expect(records.length).toBeLessThanOrEqual(10);
  for (const [index, row] of records.entries()) {
    expect(row.rank).toBe(String(index + 1));
    expect(row.href).toMatch(/^\/collections\/cardano\/[a-f0-9]{56}$/);
    expect(row.title).toBeTruthy();
    expect(row.text).toMatch(/\d+ sales?\s*·\s*Floor/);
    expect(row.volumeText).toContain("Volume");
    expect(row.overflow).toBeLessThanOrEqual(1);
    expect(row.share).toBeGreaterThanOrEqual(0);
    expect(row.share).toBeLessThanOrEqual(100);
    if (index > 0) expect(row.share).toBeLessThanOrEqual(records[index - 1].share);
  }
  const grid = await list.evaluate(element => {
    const style = getComputedStyle(element);
    return { columns: style.gridTemplateColumns.split(" ").length, flow: style.gridAutoFlow, rows: style.gridTemplateRows.split(" ").length };
  });
  expect(grid.columns).toBe(width < 768 ? 1 : 2);
  if (width >= 768) {
    expect(grid.flow).toBe("column");
    expect(grid.rows).toBe(5);
  }
  return records.map(({ href, title, text, share }) => ({ href, title, text, share }));
}

async function assertTotals(page: Page, width: number) {
  const totals = page.getByTestId("home-market-hero").getByLabel("Global market totals");
  const geometry = await totals.evaluate(element => {
    const style = getComputedStyle(element);
    const box = element.getBoundingClientRect();
    return {
      left: box.left,
      columns: style.gridTemplateColumns.split(" ").map(Number.parseFloat), gap: Number.parseFloat(style.columnGap),
      items: Array.from(element.children).map(child => {
        const label = child.querySelector("dt")!.getBoundingClientRect();
        const value = child.querySelector("dd")!.getBoundingClientRect();
        return {
          label: child.querySelector("dt")!.textContent,
          left: Math.min(label.left, value.left), right: Math.max(label.right, value.right), top: label.top,
          labelRight: label.right, valueLeft: value.left,
        };
      }),
    };
  });
  const columns = width < 768 ? 2 : 4;
  expect(geometry.columns).toHaveLength(columns);
  expect(Math.max(...geometry.columns) - Math.min(...geometry.columns)).toBeLessThanOrEqual(1);
  expect(geometry.items.map(item => item.label)).toEqual(["24h volume", "Offer TVL", "Listings", "Collections"]);
  for (const [index, item] of geometry.items.entries()) {
    const column = index % columns;
    const left = geometry.left + column * (geometry.columns[0] + geometry.gap);
    const right = left + geometry.columns[column];
    expect(item.labelRight).toBeLessThanOrEqual(item.valueLeft + 1);
    if (width >= 768) {
      expect(Math.abs((item.left + item.right) / 2 - (left + right) / 2)).toBeLessThanOrEqual(1);
      expect(Math.abs(item.top - geometry.items[0].top)).toBeLessThanOrEqual(1);
    } else {
      expect(Math.abs(item.left - left)).toBeLessThanOrEqual(1);
      expect(Math.abs(item.right - right)).toBeLessThanOrEqual(1);
      if (index >= columns) expect(item.top).toBeGreaterThan(geometry.items[index - columns].top);
    }
  }
}

for (const theme of ["light", "dark"] as const) {
  for (const width of [320, 767, 768, 1024, 1440]) {
    test(`${theme} ${width}px shares the fixed leaderboard and evenly spaced hero totals`, async ({ page }, testInfo) => {
      await page.setViewportSize({ width, height: 900 });
      await openDesign(page, "/", theme);
      await waitForHomeDesks(page);
      await assertTotals(page, width);
      const home = await assertLeaderboard(page.getByTestId("home-collections-list"), width);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      const capture = (theme === "light" && width === 1440) || (theme === "dark" && width === 320);
      if (capture) {
        await page.setViewportSize({ width, height: 1800 });
        await page.screenshot({ path: testInfo.outputPath("homepage.png") });
      }
      await openDesign(page, "/collections", theme);
      const desk = page.getByTestId("top-collections");
      await expect(desk.getByRole("radiogroup", { name: "View", exact: true })).toHaveCount(0);
      await expect(page.getByTestId("top-collections-carousel")).toHaveCount(0);
      await expect(desk.getByTestId("top-collections-filters-open")).toBeVisible();
      expect(await assertLeaderboard(desk.getByTestId("top-collections-list"), width)).toEqual(home);
      await expect(page.getByTestId("all-collections").getByPlaceholder("Search collections", { exact: true })).toBeVisible();
      await expect(page.getByTestId("all-collections").getByTestId("collection-feed")).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      if (capture) await page.screenshot({ path: testInfo.outputPath("collections.png") });
    });
  }
}

test("catalog leaderboard filters stay local, clear, and retain canonical keyboard links", async ({ page }) => {
  await openDesign(page, "/collections");
  const desk = page.getByTestId("top-collections");
  await desk.getByTestId("top-collections-filters-open").click();
  const drawer = page.getByTestId("top-collections-filters-drawer");
  await expect(drawer).toBeVisible();
  await expect(drawer.getByRole("radio", { name: "24h", exact: true })).toBeChecked();
  await drawer.getByRole("radio", { name: "24h", exact: true }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(drawer.getByRole("radio", { name: "7d", exact: true })).toBeChecked();
  await drawer.getByRole("radio", { name: "Cardano", exact: true }).click();
  await expect(drawer.getByRole("radio", { name: "Midnight", exact: true })).toBeDisabled();
  await drawer.getByRole("button", { name: "Done", exact: true }).click();
  await expect(desk).toContainText("last 7 days");
  await expect(desk.getByTestId("top-collections-filters-open")).toHaveAccessibleName("Filters, 2 active");
  await page.getByTestId("collection-filters-open").click();
  const allFilters = page.getByTestId("collection-filters-drawer");
  await expect(allFilters.getByRole("radiogroup", { name: "Chain", exact: true }).getByRole("radio", { name: "All", exact: true })).toBeChecked();
  await allFilters.getByRole("button", { name: "Done", exact: true }).click();
  await desk.getByTestId("top-collections-filters-open").click();
  await drawer.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(drawer.getByRole("radiogroup", { name: "Chain", exact: true }).getByRole("radio", { name: "All", exact: true })).toBeChecked();
  await expect(drawer.getByRole("radio", { name: "24h", exact: true })).toBeChecked();
  await expect(drawer.getByRole("button", { name: "Clear", exact: true })).toBeDisabled();
  await page.keyboard.press("Escape");
  await expect(drawer).toBeHidden();
  await expect(desk.getByTestId("top-collections-filters-open")).toBeFocused();
  await expect(desk).toContainText("last 24 hours");
  const row = desk.getByTestId("collection-row").first();
  await row.focus();
  await expect(row).toBeFocused();
  const href = await row.getAttribute("href");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`${href}$`));
});

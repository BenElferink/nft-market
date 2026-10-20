import { test, expect } from "@playwright/test";
import { readFileSync } from "node:fs";

const capture = JSON.parse(readFileSync("apps/web/e2e/fixtures/public-catalog.json", "utf8"));
const listing = capture.catalog.listings[0];

test("both feeds page beyond 500 with bounded rendered rows and a real end state", async ({ page }, testInfo) => {
  const seen = { listings: [] as number[], sales: [] as number[] };
  await page.route(/\/(listings|sales)\/page\?/, async route => {
    const url = new URL(route.request().url());
    const kind = url.pathname.includes("listings") ? "listings" : "sales";
    const offset = Number(url.searchParams.get("cursor") || 0);
    const limit = Number(url.searchParams.get("limit"));
    seen[kind].push(offset);
    const asOf = Number(url.searchParams.get("asOf"));
    const rows = Array.from({ length: Math.min(limit, 650 - offset) }, (_, n) => ({
      ...listing, id: `${kind}-${offset + n}`, name: `${kind} record ${offset + n}`,
      listedAt: new Date(asOf - offset - n).toISOString(),
      ...(kind === "sales" ? { soldAt: new Date(asOf - offset - n).toISOString(), buyer: "fixture-buyer" } : {}),
    }));
    const nextCursor = offset + limit < 650 ? String(offset + limit) : null;
    await route.fulfill({ json: { items: rows, nextCursor, hasMore: nextCursor !== null, asOf } });
  });
  await page.goto("/", { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
  for (const [kind, name, id] of [["listings", "Live listings", "live-listings"], ["sales", "Recent sales", "recent-sales"]] as const) {
    const panel = page.getByRole("region", { name, exact: true });
    await expect(panel.getByText("36 loaded · More available", { exact: true })).toBeVisible();
    await expect(panel.getByTestId(`${id}-end`)).toHaveCount(0);
    for (let index = 1; index < 19; index++) {
      await panel.getByRole("button", { name: `Load more ${name.toLowerCase()}` }).click();
      await expect(panel.getByTestId("virtual-list")).toHaveAttribute("data-total", String(Math.min(650, (index + 1) * 36)));
    }
    await expect(panel.getByTestId(`${id}-end`)).toContainText("650 results");
    await expect(panel.getByRole("button", { name: `Load more ${name.toLowerCase()}` })).toHaveCount(0);
    expect(new Set(seen[kind]).size).toBe(19);
    expect(seen[kind].filter(offset => offset > 0)).toEqual(Array.from({ length: 18 }, (_, index) => (index + 1) * 36));
    expect(Number(await panel.getByTestId("virtual-list").getAttribute("data-mounted"))).toBeLessThan(50);
    await panel.getByRole("region", { name: `${name} results` }).focus();
    await page.keyboard.press("End");
  }
  for (const width of [320, 768, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await page.getByRole("region", { name: "Live listings", exact: true }).scrollIntoViewIfNeeded();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.screenshot({ path: testInfo.outputPath(`feeds-${width}.png`) });
  }
});

test("append outage retains records and offers keyboard retry", async ({ page }) => {
  let failure = true;
  await page.route(/\/listings\/page\?/, async route => {
    const url = new URL(route.request().url());
    if (url.searchParams.has("cursor") && failure) {
      failure = false;
      return route.fulfill({ status: 503, json: { error: "Fixture outage" } });
    }
    const more = url.searchParams.has("cursor");
    const asOf = Number(url.searchParams.get("asOf"));
    const rows = Array.from({ length: more ? 1 : 36 }, (_, n) => ({ ...listing, id: `${more ? "older" : "first"}-${n}`, name: `Retained ${n}`, listedAt: new Date(asOf - n).toISOString() }));
    return route.fulfill({ json: { items: rows, nextCursor: more ? null : "next", hasMore: !more, asOf } });
  });
  await page.goto("/", { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
  const panel = page.getByRole("region", { name: "Live listings", exact: true });
  await panel.getByRole("button", { name: "Load more live listings" }).click();
  await expect(panel.getByRole("alert")).toContainText("Showing loaded results");
  await expect(panel.getByTestId("virtual-list")).toHaveAttribute("data-total", "36");
  await panel.getByRole("button", { name: "Retry live listings" }).focus();
  await page.keyboard.press("Enter");
  await expect(panel.getByTestId("live-listings-end")).toContainText("37 results");
});

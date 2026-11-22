import { mkdirSync } from "node:fs";
import { test, expect } from "@playwright/test";
import { openDesign } from "./design-lock";

const apiURL = `http://127.0.0.1:${process.env.PLAYWRIGHT_API_PORT ?? 43110}`;
const SHOTS = process.env.PROTOCOL_SHOTS_DIR;

test.afterEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
  await request.post(`${apiURL}/__fixture/release`, { data: { visible: false } });
});

for (const theme of ["light", "dark"] as const) {
  test(`protocol page shows the chain tip, merged venues and a disabled venue in ${theme} mode`, async ({ page }) => {
    const errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    await openDesign(page, "/protocol", theme);
    await expect(page.getByRole("heading", { name: "Protocol", level: 1 })).toBeVisible();
    const tip = page.getByTestId("chain-tip");
    await expect(tip.getByTestId("tip-status")).toHaveText("Synced");
    for (const label of ["Observed live slot", "Covered through", "Distance to target"]) {
      await expect(tip.getByText(label, { exact: true })).toBeVisible();
    }
    await expect(tip.getByTestId("tip-distance")).toContainText("1,752 slots");
    await expect(tip.getByTestId("tip-target")).toHaveCount(0);
    await expect(tip.getByTestId("tip-stability-note")).toHaveText("Stable target = observed slot − 2,160 slots");
    await expect(page.locator('[data-venue="jpg"]')).toHaveCount(1);
    await expect(page.locator('[data-venue="jpg"]').getByTestId("venue-listings")).toHaveText("6,200");
    const disabled = page.locator('[data-venue="tokhun"]');
    await expect(disabled.getByTestId("venue-status")).toHaveText("Disabled");
    await expect(page.getByTestId("release-missing")).toBeVisible();
    await expect(page.getByTestId("midnight-soon")).toContainText("Coming soon");
    await expect(tip.getByTestId("spark")).toHaveCount(2);
    await expect(tip.getByRole("img", { name: /^Distance to target: \d+ samples/ })).toBeVisible();
    await expect(disabled.getByTestId("venue-disabled-reason")).toContainText("Disabled for safety");
    await expect(disabled.getByTestId("venue-actions")).toHaveCount(0);
    const aggro = page.locator('[data-venue="aggro"]');
    await expect(aggro.locator('[data-action]')).toHaveCount(9);
    await expect(aggro.locator('[data-action="buy"]')).toContainText("Supported");
    await expect(aggro.locator('[data-action="migrate"]')).toContainText("Not supported");
    await expect(page.locator("header").getByRole("navigation", { name: "Main navigation" }).getByRole("link", { name: "Protocol" })).toHaveCount(0);
    expect(errors).toEqual([]);
  });
}

test("the observed age moves every second without a reload or hydration error", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", error => errors.push(error.message));
  page.on("console", message => { if (message.type() === "error" && /hydrat/i.test(message.text())) errors.push(message.text()); });
  await openDesign(page, "/protocol");
  const age = page.getByTestId("tip-age");
  await expect(age).toHaveText(/^Observed \d+ s ago$/);
  for (let i = 0; i < 2; i++) {
    const shown = await age.innerText();
    await expect(age).not.toHaveText(shown, { timeout: 3000 });
  }
  expect(errors).toEqual([]);
});

test("the chain tip updates from a browser read a minute later, without a reload", async ({ page }) => {
  await page.clock.install();
  await openDesign(page, "/protocol");
  const observed = page.getByTestId("tip-observed");
  await expect(observed).toContainText("163,450,912");
  await expect(page.getByTestId("tip-age")).toBeVisible();
  let reads = 0;
  await page.route(`${apiURL}/protocol`, async route => {
    reads++;
    const response = await route.fetch();
    const body = await response.json();
    body.chains[0].tip.observedSlot = "163451000";
    await route.fulfill({ response, json: body });
  });
  await page.evaluate(() => { (window as unknown as { sameDocument: boolean }).sameDocument = true; });
  await page.clock.fastForward(61_000);
  await expect(observed).toContainText("163,451,000");
  expect(reads).toBe(1);
  expect(await page.evaluate(() => (window as unknown as { sameDocument?: boolean }).sameDocument)).toBe(true);
});

test("protocol page never scrolls horizontally from 320px to desktop", async ({ page, request }) => {
  await request.post(`${apiURL}/__fixture/release`, { data: { visible: true } });
  await openDesign(page, "/protocol");
  await expect(page.getByTestId("chain-tip")).toBeVisible();
  await expect(page.getByTestId("release-id")).toHaveText("release-2026-11");
  // Open every disclosure so the longest content is measured too.
  await page.evaluate(() => document.querySelectorAll("details").forEach(d => { d.open = true; }));
  for (const width of [320, 390, 768, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth), `${width}px`).toBeLessThanOrEqual(width);
    const columns = await page.getByTestId("tip-covered").evaluate(el => Math.round(el.getBoundingClientRect().top));
    const distance = await page.getByTestId("tip-distance").evaluate(el => Math.round(el.getBoundingClientRect().top));
    // Three across on desktop; below 1024px observed spans the first row, covered and distance share the second.
    const observed = await page.getByTestId("tip-observed").evaluate(el => Math.round(el.getBoundingClientRect().top));
    if (width >= 1024) {
      expect(distance).toBe(columns);
      expect(observed).toBe(columns);
    } else {
      expect(distance).toBe(columns);
      expect(columns).toBeGreaterThan(observed);
    }
  }
});

test("copy buttons and links are reachable by keyboard with a visible focus style", async ({ page, request }) => {
  await request.post(`${apiURL}/__fixture/release`, { data: { visible: true } });
  await openDesign(page, "/protocol");
  await expect(page.getByTestId("release-id")).toBeVisible();
  await page.evaluate(() => document.querySelectorAll("details").forEach(d => { d.open = true; }));
  const wanted = new Set(["Copy Ask script hash", "Copy Blueprint SHA-256", "View Ask script hash on explorer", "Fee benefits", "Copy payment hash of jpg-v2-ask"]);
  const seen = new Set<string>();
  for (let i = 0; i < 160 && seen.size < wanted.size; i++) {
    await page.keyboard.press("Tab");
    const focus = await page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null;
      if (!el || el === document.body) return null;
      const style = getComputedStyle(el);
      const outlined = style.outlineStyle !== "none" && parseFloat(style.outlineWidth) > 0;
      return { name: el.getAttribute("aria-label") ?? el.textContent?.trim() ?? "", visible: outlined || style.boxShadow !== "none" };
    });
    if (focus && wanted.has(focus.name)) {
      expect(focus.visible, `focus style on "${focus.name}"`).toBe(true);
      seen.add(focus.name);
    }
  }
  expect([...seen].sort()).toEqual([...wanted].sort());
});

test("protocol page keeps the shell and offers a retry when its reads fail", async ({ page, request }) => {
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: ["/protocol"] } });
  const response = await page.goto("/protocol");
  expect(response?.status()).toBe(200);
  await expect(page.locator("main").getByRole("alert")).toContainText("Protocol facts could not be loaded");
  await expect(page.getByRole("button", { name: "Try again" })).toBeVisible();
  await expect(page.locator("header")).toBeVisible();
});

test("protocol page screenshots", async ({ page, request }) => {
  test.skip(!SHOTS, "set PROTOCOL_SHOTS_DIR to capture screenshots");
  mkdirSync(SHOTS!, { recursive: true });
  await request.post(`${apiURL}/__fixture/release`, { data: { visible: true } });
  for (const theme of ["light", "dark"] as const) {
    await openDesign(page, "/protocol", theme);
    await expect(page.getByTestId("release-id")).toBeVisible();
    await page.evaluate(() => document.querySelectorAll("details").forEach(d => { d.open = true; }));
    for (const width of [320, 390, 768, 1024, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await page.screenshot({ path: `${SHOTS}/protocol-${width}-${theme}.png`, fullPage: true });
    }
  }
});

import { test, expect, type Page } from "@playwright/test";
import { cardanoHexToBech32, stakeAddressFrom } from "@aggro/tx/address";
import { openDesign } from "./design-lock";
import { backRestores, elements, keyboardPath, nestedScrollers, toBottom, total } from "./window-feed-helpers";

// Favorites on the window feed (archived NFT-456). Needs a wallet session, so it runs in the storefront QA harness
// (`playwright.storefront-qa.config.ts`), where the "buyer" role is a connected mock wallet.
test.setTimeout(120_000);

const FAVORITES = 100;
const policy = "8".repeat(56);
const units = Array.from({ length: FAVORITES }, (_, index) => policy + index.toString(16).padStart(4, "0"));
// The harness's "buyer": the mock session derives its stake address from this base address, and the book is keyed by it.
const buyer = cardanoHexToBech32("01" + "12".repeat(28) + "34".repeat(28))!;
const book = JSON.stringify({ [stakeAddressFrom(buyer)!.toLowerCase()]: units.map((unit, index) => ({ chain: "cardano", unit, savedAt: 1_000_000 - index })) });

async function open(page: Page, role: "buyer" | "guest" = "buyer") {
  await page.addInitScript(({ role, book }) => {
    localStorage.setItem("aggro_qa_role", role);
    if (!localStorage.getItem("aggro-favorites")) localStorage.setItem("aggro-favorites", book);
  }, { role, book });
  await openDesign(page, "/favorites");
  if (role === "guest") return null;
  const feed = page.getByTestId("favorites-grid");
  await expect(feed).toBeVisible({ timeout: 20_000 });
  await expect.poll(() => total(feed), { timeout: 20_000 }).toBe(FAVORITES);
  return feed;
}

test("a guest is asked to connect", async ({ page }) => {
  await open(page, "guest");
  await expect(page.getByRole("heading", { name: "Connect to view favorites" })).toBeVisible();
  await expect(page.getByTestId("favorites-grid")).toHaveCount(0);
  expect(await nestedScrollers(page)).toEqual([]);
});

test("no nested scroller, and the saved favorites stay within the DOM budget", async ({ page }) => {
  const feed = (await open(page))!;
  await expect(page.getByTestId("favorites-grid-list")).toHaveCSS("overflow-y", "visible");
  expect(await nestedScrollers(page)).toEqual([]);
  const doms: { page: number; feed: number }[] = [];
  const height = await page.evaluate(() => document.documentElement.scrollHeight);
  for (let y = 0; y < height; y += Math.round(height / 12)) {
    await page.evaluate(top => window.scrollTo(0, top), y);
    await page.waitForTimeout(120);
    doms.push(await elements(feed));
  }
  for (const scope of ["feed", "page"] as const) expect(Math.max(...doms.map(sample => sample[scope])), `${scope} DOM`).toBeLessThanOrEqual(2000);
  expect(Number(await feed.getAttribute("data-mounted"))).toBeLessThan(40);
});

test("the end of the list and the footer are reachable", async ({ page }) => {
  await open(page);
  await expect(async () => {
    await toBottom(page);
    await expect(page.locator("footer").last()).toBeInViewport({ timeout: 500 });
    await expect(page.getByText("You’ve reached the end of recorded favorites.")).toBeInViewport({ timeout: 500 });
  }).toPass({ timeout: 20_000, intervals: [300] });
});

test("keyboard: skip link lands past the list, Tab walks through unmounted rows", async ({ page }) => {
  await open(page);
  await keyboardPath(page, 7);
});

test("Back restores the scroll position to within a row", async ({ page }) => {
  const feed = (await open(page))!;
  await backRestores(page, feed, '[data-testid="listing-card"]', 'a[href^="/asset/"][title]', /\/asset\//);
});

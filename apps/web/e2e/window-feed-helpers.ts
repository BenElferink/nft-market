import { expect, type Locator, type Page } from "@playwright/test";

// Shared checks for the window-feed specs (archived NFT-456).

export const total = async (feed: Locator) => Number(await feed.getAttribute("data-total"));
export const toBottom = (page: Page) => page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
/** Elements in the whole document, and in the feed alone. */
export const elements = (feed: Locator) => feed.evaluate(node => ({ page: document.querySelectorAll("*").length, feed: node.querySelectorAll("*").length }));
export const median = (values: number[]) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];

/** Any element in the main content that scrolls by itself would trap the wheel. */
export async function nestedScrollers(page: Page) {
  return page.evaluate(() => [...document.querySelectorAll<HTMLElement>("main *")]
    .filter(node => {
      const style = getComputedStyle(node);
      return /(auto|scroll)/.test(style.overflowY) && node.scrollHeight > node.clientHeight + 1 && node.clientHeight > 0 && !node.closest("[role=dialog]");
    })
    .map(node => node.getAttribute("data-testid") ?? node.tagName));
}

/** Tab walks through rows that are not mounted yet; the skip link lands past the list. */
export async function keyboardPath(page: Page, minRows: number) {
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
  expect(seen.size).toBeGreaterThan(minRows);
  await clear();
  await page.evaluate(() => window.scrollTo(0, 0));
  await skip.focus();
  await page.keyboard.press("Enter");
  await expect.poll(() => page.evaluate(() => document.activeElement?.id !== "" && !(document.activeElement as HTMLElement).closest("[role=feed]"))).toBe(true);
}

/** Scrolls into the list, follows the link of a card in view, and returns with Back: the card must be back within a row of where it was. */
export async function backRestores(page: Page, feed: Locator, cardSelector: string, nameSelector: string, hrefPattern: RegExp) {
  for (let step = 0; step < 3; step++) {
    await toBottom(page);
    await page.waitForTimeout(700);
  }
  await page.evaluate(() => window.scrollBy(0, -1500));
  await page.waitForTimeout(500);
  const anchor = await page.evaluate(({ cardSelector, nameSelector }) => {
    const card = [...document.querySelectorAll<HTMLElement>(cardSelector)].find(node => node.getBoundingClientRect().top > 160);
    const name = card?.querySelector(nameSelector)?.textContent?.trim();
    return card && name ? { name, top: card.getBoundingClientRect().top } : null;
  }, { cardSelector, nameSelector });
  expect(anchor).not.toBeNull();
  const rowHeight = await page.evaluate(selector => document.querySelector<HTMLElement>(selector)!.getBoundingClientRect().height, cardSelector);
  const card = page.locator(cardSelector).filter({ has: page.locator(nameSelector).filter({ hasText: new RegExp(`^${anchor!.name}$`) }) });
  await page.waitForTimeout(400);
  await card.first().locator(nameSelector).first().click();
  await expect(page).toHaveURL(hrefPattern);
  await page.goBack();
  await expect(card).toBeVisible({ timeout: 15_000 });
  await expect.poll(async () => Math.abs((await card.boundingBox())!.y - anchor!.top), { timeout: 10_000 }).toBeLessThanOrEqual(rowHeight + 12);
  expect(await total(feed)).toBeGreaterThan(0);
}

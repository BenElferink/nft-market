import { expect, type Locator, type Page } from "@playwright/test";

export async function assetCard(card: Locator) {
  await expect(card).toBeVisible();
  await expect(card).toHaveAttribute("data-asset-card", "true");
  await expect(card).toHaveClass(/asset-card/);
  await expect(card.locator("a a, a button, a input, a select")).toHaveCount(0);
  const box = await card.evaluate(element => {
    const edge = element.getBoundingClientRect().right;
    const culprit = Array.from(element.querySelectorAll("*")).find(child => child.getBoundingClientRect().right > edge + 1);
    return {
      overflow: element.scrollWidth - element.clientWidth,
      radius: Number.parseFloat(getComputedStyle(element).borderRadius),
      culprit: culprit ? `${culprit.tagName.toLowerCase()}.${String(culprit.className)} ${culprit.textContent?.trim().slice(0, 40)}` : "",
    };
  });
  expect(box.overflow, box.culprit).toBeLessThanOrEqual(1);
  expect(box.radius).toBe(20);
  const overlay = card.getByTestId("asset-card-badges");
  await expect(overlay).toHaveCSS("flex-wrap", "nowrap");
  const slots = await overlay.evaluate(element => Array.from(element.children).map(child => {
    const bounds = child.getBoundingClientRect();
    return { left: bounds.left, right: bounds.right };
  }));
  if (slots.length === 2) expect(slots[0].right).toBeLessThanOrEqual(slots[1].left + 1);
  const art = card.locator(":scope > .aspect-square, :scope > a > .aspect-square").first();
  const bounds = (await art.boundingBox())!;
  expect(Math.abs(bounds.width - bounds.height)).toBeLessThanOrEqual(1);
}

export async function pageFits(page: Page) {
  expect(await page.evaluate(() => Math.max(document.documentElement.scrollWidth, document.body.scrollWidth) <= innerWidth + 1)).toBe(true);
}

export async function accessibleCardRoute(page: Page, link: Locator) {
  await page.keyboard.press("Tab");
  await link.focus();
  await expect(link).toBeFocused();
  await expect(link).toHaveCSS("outline-width", "2px");
  const href = await link.getAttribute("href");
  expect(href).toMatch(/^\/(?:asset|collections)\/cardano\/[a-f0-9]+$/);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`${href}$`));
}

import { expect, test } from "@playwright/test";

for (const width of [320, 768, 1440]) {
  test(`prototype-named attributes filter and clear with keyboard at ${width}px`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 900 });
    const errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.goto(`/collections/cardano/${"f".repeat(54)}42`, { waitUntil: "domcontentloaded" });
    await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Metadata traits", exact: true })).toBeVisible();
    for (const trait of ["__proto__", "constructor", "toString"]) {
      await page.getByRole("button", { name: /^Filters/ }).click();
      const filter = page.getByTestId(`asset-trait-${trait}`);
      await expect(filter).toHaveAttribute("data-value", "");
      await filter.focus();
      await page.keyboard.press("ArrowDown");
      await expect(page.getByRole("option", { name: "All", exact: true })).toBeFocused();
      await page.keyboard.press("ArrowDown");
      await expect(page.getByRole("option", { name: "Captain", exact: true })).toBeFocused();
      if (trait === "__proto__" && width !== 768) {
        await page.screenshot({ path: testInfo.outputPath(`attribute-menu-${width}.png`), animations: "disabled" });
      }
      await page.keyboard.press("Enter");
      await expect(filter).toHaveAttribute("data-value", "Captain");
      await page.getByRole("button", { name: "Done", exact: true }).click();
      await expect(page.getByTestId("listing-card").filter({ hasText: "Trait Captain" })).toBeVisible();
      await expect(page.getByTestId("listing-card").filter({ hasText: "Trait Scout" })).toHaveCount(0);
      await page.getByRole("button", { name: /^Filters/ }).click();
      await page.getByRole("button", { name: "Clear", exact: true }).click();
      await expect(filter).toHaveAttribute("data-value", "");
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
      await page.getByRole("button", { name: "Done", exact: true }).click();
      await expect(page.getByTestId("listing-card").filter({ hasText: "Trait Scout" })).toBeVisible();
    }
    expect(errors).toEqual([]);
  });
}

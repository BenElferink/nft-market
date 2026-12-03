import { test, expect } from "@playwright/test";
import { THEME_STORAGE_KEY } from "@aggro/types";

test.describe("theme", () => {
  test("manual dark survives reload", async ({ page }) => {
    await page.goto("/");
    // The color mode control lives in the Menu drawer.
    await page.getByRole("button", { name: "Menu", exact: true }).click();
    await page.locator('[data-theme-option="dark"]').click();
    await expect(page.locator("html")).toHaveClass(/dark/);
    await page.reload();
    await expect(page.locator("html")).toHaveClass(/dark/);
    const stored = await page.evaluate(
      (key) => localStorage.getItem(key),
      THEME_STORAGE_KEY,
    );
    expect(stored).toBe("dark");
  });

  test("system follows color scheme", async ({ page }) => {
    await page.emulateMedia({ colorScheme: "light" });
    await page.goto("/");
    await page.getByRole("button", { name: "Menu", exact: true }).click();
    await page.locator('[data-theme-option="system"]').click();
    await expect(page.locator("html")).toHaveClass(/light/);
  });

  test("dark when matchMedia is missing", async ({ page }) => {
    await page.addInitScript(() => {
      // @ts-expect-error test stub
      window.matchMedia = undefined;
    });
    await page.goto("/");
    await expect(page.locator("html")).toHaveClass(/dark/);
  });
});

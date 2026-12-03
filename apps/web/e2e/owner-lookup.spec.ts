import { expect, test } from "@playwright/test";
import { UNIT_ALPHA } from "./design-lock";

const paymentOwner = "Ae2tdPwUPEYwFx4dmJheyNPPYXtvHbJLeCaA96o6Y2iiUL18cAt7AizN2zG";

for (const width of [320, 768, 1440]) {
  test(`owner lookup recovers explicitly without changing trading eligibility at ${width}px`, async ({ page }, testInfo) => {
    test.setTimeout(120_000);
    await page.setViewportSize({ width, height: 900 });
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    let lookups = 0;
    let recovered = false;
    await page.route(`**/assets/cardano/${UNIT_ALPHA}/owner`, async (route) => {
      lookups += 1;
      // #404: the API answers an unreadable owner with a typed unknown, never a 5xx.
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(!recovered
          ? { address: null, stakeAddress: null, reason: "unavailable" }
          : { address: paymentOwner, stakeAddress: null }),
      });
    });
    await page.goto(`/asset/cardano/${UNIT_ALPHA}`, { waitUntil: "domcontentloaded" });
    await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
    // #373: the indexed seller shows while the owner read retries quietly;
    // only after the quiet retries fail does the panel report it.
    await expect(page.getByText("Indexed seller", { exact: true })).toBeVisible();
    await expect(page.getByRole("alert").filter({ hasText: "Live owner unavailable." })).toBeVisible({ timeout: 40_000 });
    const retry = page.getByRole("button", { name: "Retry owner lookup" });
    await expect(retry).toBeVisible();
    const box = await retry.boundingBox();
    // #374 made this a small inline button (btn-sm).
    expect(box?.height).toBeGreaterThanOrEqual(32);
    await page.screenshot({ path: testInfo.outputPath("owner-unavailable.png"), fullPage: true });
    // Development Strict Mode may mount the effect twice. Keep the upstream
    // unavailable until this explicit action instead of counting mounts.
    const beforeRetry = lookups;
    recovered = true;
    await retry.focus();
    await page.keyboard.press("Enter");
    // #424: the owner renders as a FullValue, which carries the address in data-value.
    await expect(page.getByTestId("asset-owner")).toHaveAttribute("data-value", paymentOwner);
    await expect(retry).toHaveCount(0);
    expect(lookups).toBe(beforeRetry + 1);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
    await page.screenshot({ path: testInfo.outputPath("owner-recovered.png"), fullPage: true });
    await page.getByTestId("listing-actions").getByRole("button", { name: "Buy", exact: true }).click();
    await expect(page.getByTestId("tx-confirm-error")).toContainText("contract release is being prepared");
    await expect(page.getByTestId("tx-confirm")).toBeDisabled();
    expect(errors).toEqual([]);
  });
}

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
      await route.fulfill({
        status: recovered ? 200 : 503,
        contentType: "application/json",
        body: JSON.stringify(!recovered
          ? { error: "Owner lookup unavailable." }
          : { address: paymentOwner, stakeAddress: null }),
      });
    });
    await page.goto(`/asset/cardano/${UNIT_ALPHA}`, { waitUntil: "domcontentloaded" });
    await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
    await expect(page.getByRole("alert").filter({ hasText: "Live owner unavailable." })).toBeVisible();
    await expect(page.getByText("Indexed seller", { exact: true })).toBeVisible();
    const retry = page.getByRole("button", { name: "Retry owner lookup" });
    await expect(retry).toBeVisible();
    const box = await retry.boundingBox();
    expect(box?.height).toBeGreaterThanOrEqual(44);
    await page.screenshot({ path: testInfo.outputPath("owner-unavailable.png"), fullPage: true });
    // Development Strict Mode may mount the effect twice. Keep the upstream
    // unavailable until this explicit action instead of counting mounts.
    const beforeRetry = lookups;
    recovered = true;
    await retry.focus();
    await page.keyboard.press("Enter");
    await expect(page.getByTestId("asset-owner")).toHaveAttribute("title", paymentOwner);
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

import { test, expect } from "@playwright/test";

// Runs against the full local app with its loopback wallet/catalog fixture.
// Production builds contain neither the wallet override nor this fixture endpoint.
const qaURL = process.env.AGGRO_HOLDER_QA_URL;
const fixtureURL = process.env.AGGRO_HOLDER_QA_API_URL ?? "http://127.0.0.1:43121";
test.describe("connected holder benefits (local actual-app fixture)", () => {
  test.skip(!qaURL, "Set AGGRO_HOLDER_QA_URL to the full local app with a connected mock wallet.");
  for (const width of [320, 768, 1440]) for (const theme of ["light", "dark"] as const) {
    test(`${width}px ${theme}: compact fees, fallback art and full purchase review`, async ({ page, request }) => {
      await request.get(`${fixtureURL}/__holder-qa?state=unverified`);
      const errors: string[] = [];
      const cidRequests: string[] = [];
      page.on("pageerror", error => errors.push(error.message));
      page.on("request", item => { if (/\/ipfs\/(?!asset\/)/.test(new URL(item.url()).pathname)) cidRequests.push(item.url()); });
      await page.setViewportSize({ width, height: 900 });
      await page.emulateMedia({ colorScheme: theme, reducedMotion: "reduce" });
      await page.goto(`${qaURL}/discounts`);
      await expect(page.getByRole("heading", { name: "Your Aggro fees" })).toBeVisible();
      await expect(page.locator("html")).toHaveClass(new RegExp(theme));
      const benefit = page.getByTestId("holder-benefits");
      await expect(benefit.getByText("BF3D")).toBeVisible();
      await expect(page.getByRole("table", { name: "Aggro service fee tiers" })).toBeVisible();
      await expect(page.getByRole("row")).toHaveCount(5);
      await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "99");
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      await page.screenshot({path:test.info().outputPath("discounts.png"),fullPage:true});
      await benefit.getByRole("button", { name: "Buy lowest on Aggro" }).focus();
      await page.keyboard.press("Enter");
      const drawer = page.getByTestId("tx-confirm-drawer");
      await expect(drawer.getByTestId("fee-breakdown")).toContainText("42");
      await expect(drawer.getByTestId("fee-breakdown")).toContainText("5");
      await expect(drawer.getByTestId("tx-confirm")).toBeEnabled();
      await expect(drawer.getByText(/Current fee tier: 0/)).toBeVisible();
      expect(await drawer.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
      await page.keyboard.press("Escape");
      await expect(drawer).not.toBeVisible();
      await expect(benefit.getByRole("button", { name: "Buy lowest on Aggro" })).toBeFocused();
      expect(errors).toEqual([]);
      expect(cidRequests).toEqual([]);
    });
  }
  test("explicit proof refresh applies server-personalized fees", async ({ page, request }) => {
    await request.get(`${fixtureURL}/__holder-qa?state=unverified`);
    await page.goto(`${qaURL}/discounts`);
    await page.getByRole("button", { name: "Verify holder benefit" }).click();
    await expect(page.getByTestId("holder-benefits").getByText("Applied", { exact: true })).toBeVisible();
    await expect(page.getByRole("row").filter({ hasText: "0–99" })).toContainText("4 ADA");
    await expect(page.getByLabel("Original 5 ADA, holder discount 1 ADA, final 4 ADA", { exact: true })).toBeVisible();
    await expect(page.getByLabel("Original 25 ADA, holder discount 5 ADA, final 20 ADA", { exact: true })).toBeVisible();
    await expect(page.getByRole("row").filter({ hasText: "300+" })).toContainText("1 ADA");
  });
  test("sold out, self listings and stale quotes never choose a replacement", async ({ page, request }) => {
    for (const state of ["sold-out", "self"]) {
      await request.get(`${fixtureURL}/__holder-qa?state=${state}`);
      await page.goto(`${qaURL}/discounts`);
      await expect(page.getByRole("button", { name: "Buy lowest on Aggro" })).toBeDisabled();
    }
    await request.get(`${fixtureURL}/__holder-qa?state=stale`);
    await page.goto(`${qaURL}/discounts`);
    await page.getByRole("button", { name: "Buy lowest on Aggro" }).click();
    await expect(page.getByTestId("tx-confirm-error")).toContainText("no replacement was selected");
    await expect(page.getByTestId("tx-confirm")).toBeDisabled();
  });
});

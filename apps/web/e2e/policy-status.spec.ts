import { test, expect } from "@playwright/test";
import { POLICY_HERO, collectionPath, openDesign } from "./design-lock";

const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43110)}`;

test.afterEach(async ({ request }) => {
  expect((await request.post(`${apiURL}/__fixture/policy`, {
    data: { mode: "captured" },
  })).ok()).toBe(true);
});

for (const width of [320, 768, 1440]) {
  for (const [mode, label] of [
    ["locked", "Locked"],
    ["open", "Open"],
    ["scheduled", "Locks"],
    ["unknown", "Unknown"],
  ] as const) {
    test(`${width}px collection header shows ${mode} policy without clipping`, async ({ page, request }) => {
      const runtimeErrors: string[] = [];
      page.on("pageerror", (error) => runtimeErrors.push(error.message));
      page.on("console", (message) => {
        if (message.type() === "error" && /hydrat/i.test(message.text())) {
          runtimeErrors.push(message.text());
        }
      });
      expect((await request.post(`${apiURL}/__fixture/policy`, {
        data: { mode },
      })).ok()).toBe(true);
      await page.setViewportSize({ width, height: 900 });
      await openDesign(page, collectionPath(POLICY_HERO));
      const quote = page.getByTestId("collection-quotes").locator('[data-quote="policy"]');
      await expect(quote.getByText(label, { exact: true })).toBeVisible();
      if (mode === "unknown") {
        await expect(quote.getByTestId("policy-lock")).toHaveCount(0);
      } else {
        await expect(quote.getByTestId("policy-lock")).toHaveAttribute("data-locked", String(mode === "locked"));
      }
      if (mode === "scheduled") {
        const date = quote.getByLabel("2099-07-18T14:23:45.000Z");
        await expect(date).toBeVisible();
        await expect(date).toHaveAttribute("datetime", "2099-07-18T14:23:45.000Z");
        await expect(quote.getByText("14:23:45 UTC")).toBeVisible();
        const quoteBox = await quote.boundingBox();
        const dateBox = await date.boundingBox();
        expect(quoteBox && dateBox).toBeTruthy();
        expect(dateBox!.x + dateBox!.width).toBeLessThanOrEqual(quoteBox!.x + quoteBox!.width + 1);
        await page.locator(".collection-profile").screenshot({ path: `${process.env.QA_EVIDENCE_DIR ?? "test-results/policy-status"}/policy-status-${width}.png` });
      }
      expect(await quote.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      expect(runtimeErrors).toEqual([]);
    });
  }
}

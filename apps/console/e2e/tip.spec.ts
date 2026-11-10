import { expect, test } from "@playwright/test";
import path from "node:path";

test("pipeline tip, target and details expire together and remain usable at navigation breakpoints", async ({
  page,
}) => {
  expect((await page.request.post("/__test/reset-login-budget")).status()).toBe(
    204,
  );
  await page.goto("/");
  await page.getByLabel("Owner password").fill("console-browser-only-password");
  await page.getByRole("button", { name: "Enter control room" }).click();
  await expect(page).toHaveURL(/\/indexers$/);
  for (const state of ["current", "stale", "unavailable"]) {
    expect(
      (await page.request.post(`/__test/tip-state?state=${state}`)).status(),
    ).toBe(204);
    await page.reload();
    const tip = page.getByRole("region", { name: "Chain tip" });
    await expect(tip).toContainText(
      state === "current" ? "Observed live slot" : "Last observed slot",
    );
    const first = await (await page.request.get("/api/v1/indexers")).json();
    const second = await (await page.request.get("/api/v1/indexers")).json();
    expect(first.data.tipStatus).toBe(state === "current" ? "ok" : state);
    expect(second.data.tipObservedAt).toBe(first.data.tipObservedAt);
    const detail = await (
      await page.request.get("/api/v1/pipeline/node?id=stage%3Ahistory")
    ).json();
    if (state === "current") {
      await expect(
        tip
          .locator(".chain-position > div")
          .filter({ hasText: "Stable target" })
          .getByText("2,840", { exact: true }),
      ).toBeVisible();
      expect(detail.metrics.stableTargetSlot).toBe(2840);
      expect(detail.metrics.lagSlots).toBe(2540);
    } else {
      await expect(
        tip
          .locator(".chain-position > div")
          .filter({ hasText: "Stable target" })
          .getByText("Unknown", { exact: true }),
      ).toBeVisible();
      expect(detail.metrics.stableTargetSlot).toBeNull();
      expect(detail.metrics.lagSlots).toBeNull();
      if (state === "stale")
        await expect(tip).toContainText("older than two minutes");
    }
  }
  for (const width of [320, 699, 700, 701, 768, 1099, 1100, 1101, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    await expect
      .poll(() =>
        page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      )
      .toBe(true);
    await page.getByRole("link", { name: "Providers", exact: true }).click();
    await expect(
      page.getByRole("heading", { name: "Providers", exact: true }),
    ).toBeVisible();
    await expect
      .poll(() =>
        page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      )
      .toBe(true);
    const artifactDir = process.env.CONSOLE_REVIEW_ARTIFACT_DIR;
    if (artifactDir && [320, 1440].includes(width))
      await page.screenshot({
        path: path.join(artifactDir, `providers-focus-${width}.png`),
        fullPage: true,
      });
    await page.getByRole("link", { name: "Pipeline", exact: true }).click();
  }
  await page.getByRole("button", { name: "Sign out" }).click();
});

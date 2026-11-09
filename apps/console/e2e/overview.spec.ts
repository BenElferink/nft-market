import { expect, test } from "@playwright/test";
import path from "node:path";

test("overview and Render layout remain usable across their breakpoints without native requests", async ({ page }) => {
  const errors: string[] = [];
  const evidenceRequests: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("request", (request) => {
    if (request.resourceType() === "fetch") evidenceRequests.push(request.url());
  });
  expect((await page.request.post("/__test/reset-login-budget")).status()).toBe(204);
  await page.goto("/");
  await page.getByLabel("Owner password").fill("console-browser-only-password");
  await page.getByRole("button", { name: "Enter control room" }).click();
  await expect(page).toHaveURL(/\/overview$/);
  const artifactDir = process.env.CONSOLE_REVIEW_ARTIFACT_DIR;
  for (const width of [320, 599, 600, 601, 768, 1099, 1100, 1101, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    await page.getByRole("link", { name: "Overview", exact: true }).click();
    await expect(page.getByRole("heading", { name: "System overview" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Broker observation" })).toContainText("historical");
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    const pipeline = page.getByRole("link", { name: "Inspect pipeline" });
    await pipeline.focus();
    await expect(pipeline).toBeFocused();
    if (artifactDir && [320, 768, 1440].includes(width)) await page.screenshot({ path: path.join(artifactDir, `overview-${width}.png`), fullPage: true });
    await page.getByRole("link", { name: "Render", exact: true }).click();
    await expect(page.getByRole("region", { name: "Render service layout" })).toContainText("no live status or instance inventory");
    await expect(page.getByRole("link", { name: "Open Render dashboard" })).toHaveAttribute("href", "https://dashboard.render.com");
    const details = page.getByText("Readiness, lease and archive details", { exact: true });
    await details.focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("table", { name: "Broker readiness details" })).toBeVisible();
    await page.keyboard.press("Enter");
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    if (artifactDir && [320, 768, 1440].includes(width)) await page.screenshot({ path: path.join(artifactDir, `render-layout-${width}.png`), fullPage: true });
  }
  const origin = new URL(page.url()).origin;
  expect(evidenceRequests.every((url) => url.startsWith(`${origin}/api/v1/`))).toBe(true);
  expect(evidenceRequests.some((url) => url.includes("refresh="))).toBe(false);
  expect(errors).toEqual([]);
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByLabel("Owner password")).toBeVisible();
  await expect(page.getByRole("region", { name: "Render service layout" })).toHaveCount(0);
});

test("Render service layout survives a runtime outage without inventing service health", async ({ page }) => {
  expect((await page.request.post("/__test/reset-login-budget")).status()).toBe(204);
  await page.route("**/api/v1/runtime", (route) => route.fulfill({ status: 503, json: {} }));
  await page.goto("/infrastructure");
  await page.getByLabel("Owner password").fill("console-browser-only-password");
  await page.getByRole("button", { name: "Enter control room" }).click();
  await expect(page.getByRole("alert")).toContainText("could not load this source");
  await expect(page.getByRole("region", { name: "Render service layout" })).toBeVisible();
  await expect(page.getByRole("region", { name: "Broker process samples" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Open Render dashboard" })).toBeVisible();
  await page.getByRole("button", { name: "Sign out" }).click();
});

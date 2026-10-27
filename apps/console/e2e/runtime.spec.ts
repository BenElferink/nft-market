import { expect, test } from "@playwright/test";
import path from "node:path";

test.skip(process.env.CONSOLE_BROWSER_RUNTIME !== "cloud-run", "Managed-runtime fixture is opt-in");

for (const width of [320, 768, 1440]) {
  test(`managed runtime evidence and keyboard controls fit ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 1000 });
    const nativeRequests: string[] = [];
    page.on("request", (request) => {
      if (request.url().includes("refresh=platform")) nativeRequests.push(request.url());
    });
    expect((await page.request.post("/__test/reset-login-budget")).status()).toBe(204);
    await page.goto("/infrastructure");
    await page.getByLabel("Owner password").fill("console-browser-only-password");
    await page.getByRole("button", { name: "Enter control room" }).click();
    await expect(page.getByRole("heading", { name: "Managed runtime evidence" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Continuous workers" })).toContainText(/stale/i);
    await expect(page.getByRole("region", { name: "Capacity decisions & limits" })).toContainText("cost_stale");
    const counts = page.getByRole("region", { name: "Native instance & disk samples" });
    await expect(counts.getByRole("cell", { name: "0", exact: true })).toBeVisible();
    expect(nativeRequests).toHaveLength(0);

    const collect = page.getByRole("button", { name: "Collect platform evidence" });
    await collect.focus();
    await page.keyboard.press("Enter");
    await expect.poll(() => nativeRequests.length).toBe(1);
    await expect(collect).toBeEnabled();

    const scroll = page.getByRole("region", { name: "Configured Cloud Run resources table" });
    await scroll.focus();
    await expect(scroll).toBeFocused();
    await page.keyboard.press("ArrowRight");
    await page.getByText("Kubernetes history · not applicable to the selected runtime", { exact: true }).focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("heading", { name: "Workloads & owners", exact: true })).toBeVisible();
    await expect(page.getByRole("region", { name: "Workloads & owners", exact: true })).toContainText(/historical/i);
    const replicas = page.getByRole("table", { name: "public workloads" });
    await expect(replicas.getByRole("columnheader", { name: "Desired Replicas" })).toBeVisible();
    await expect(replicas.getByRole("cell", { name: "0", exact: true })).toHaveCount(5);
    await expect(replicas.getByRole("cell", { name: "No", exact: true })).toBeAttached();
    const poolers = page.getByRole("table", { name: "CNPG pooler owner configuration" });
    await expect(poolers.getByRole("columnheader", { name: "Desired Instances" })).toBeAttached();
    await expect(poolers).toContainText("pooler-browser-fixture");
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

    const artifactDir = process.env.CONSOLE_REVIEW_ARTIFACT_DIR;
    if (artifactDir) await page.screenshot({ path: path.join(artifactDir, `runtime-managed-${width}.png`), fullPage: true });
    await page.getByRole("link", { name: "Database", exact: true }).click();
    await expect(page.getByRole("region", { name: "Cloud SQL configuration" })).toContainText(/stale/i);
    await expect(page.getByRole("region", { name: "Cloud SQL backup evidence" })).toContainText(/unavailable/i);
    const recovery = page.getByRole("region", { name: "Recovery window" });
    await expect(recovery).toContainText("At least 7 days of reported duration");
    await expect(recovery).toContainText("Restore verification remains unknown");
    await expect(page.getByRole("region", { name: "Evidence archive" })).toContainText("archive_operation_failed");
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    if (artifactDir && width !== 768) await page.screenshot({ path: path.join(artifactDir, `runtime-database-${width}.png`), fullPage: true });

    expect((await page.request.post("/__test/recovery-state?state=observed")).status()).toBe(204);
    await page.goto("/indexers");
    await page.getByText("Worker, provider, recovery, archive & capacity evidence", { exact: true }).click();
    const automatic = page.getByRole("region", { name: "Automatic Ogmios recovery" });
    await expect(automatic).toContainText("bounded automatic retries continue");
    await expect(automatic).toContainText("This sample is truncated");
    await expect(automatic.getByRole("table", { name: "Automatic recovery episodes" })).toContainText("throttled");
    const episodeScroll = automatic.getByRole("region", { name: "Automatic recovery episodes table" });
    await episodeScroll.focus();
    await expect(episodeScroll).toBeFocused();
    await page.keyboard.press("ArrowRight");
    const attempts = automatic.getByText("Recent connection attempts", { exact: true });
    await attempts.focus();
    await page.keyboard.press("Enter");
    await expect(automatic.getByRole("table", { name: "Recent automatic recovery attempts" })).toBeVisible();
    await expect(automatic).toContainText("Those claims remain unproved");
    expect(await automatic.getByRole("button").count()).toBe(0);
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    if (artifactDir) await page.screenshot({ path: path.join(artifactDir, `runtime-recovery-${width}.png`), fullPage: true });
    await page.getByRole("link", { name: "Sources", exact: true }).click();
    await expect(page.getByRole("region", { name: "Automatic Ogmios recovery" })).toContainText("Sampled Ogmios recovery summary");
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

    const runtime = await page.request.get("/api/v1/runtime");
    expect(runtime.status()).toBe(200);
    expect(await runtime.text()).not.toContain("browser-private");
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByLabel("Owner password")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Managed runtime evidence" })).toHaveCount(0);
    expect((await page.request.get("/api/v1/runtime?refresh=platform")).status()).toBe(401);
  });
}

test("recovery cache preserves empty, denied, malformed, old and stale states", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 1000 });
  expect((await page.request.post("/__test/reset-login-budget")).status()).toBe(204);
  await page.goto("/indexers");
  await page.getByLabel("Owner password").fill("console-browser-only-password");
  await page.getByRole("button", { name: "Enter control room" }).click();
  await expect(page.getByRole("button", { name: "Sign out" })).toBeVisible();
  const cases = [
    ["empty", "No retained recovery episodes were observed", "ok"],
    ["resolved", "Logical resolution does not prove physical session closure", "ok"],
    ["unavailable", "The collector cannot read the safe recovery observation", "unavailable"],
    ["malformed", "The cached recovery observation is missing or invalid", "unavailable"],
    ["old", "The cached recovery observation is missing or invalid", "unavailable"],
    ["stale", "Historical values below have not been verified as current", "stale"],
  ];
  for (const [state, text, status] of cases) {
    expect((await page.request.post(`/__test/recovery-state?state=${state}`)).status()).toBe(204);
    await page.reload();
    await page.getByText("Worker, provider, recovery, archive & capacity evidence", { exact: true }).click();
    const panel = page.getByRole("region", { name: "Automatic Ogmios recovery" });
    await expect(panel).toContainText(text);
    const response = await page.request.get("/api/v1/runtime");
    const runtime = await response.json();
    expect(runtime.sources.providerRecovery.status).toBe(status);
    expect(JSON.stringify(runtime)).not.toContain("browser-private");
    if (status === "unavailable") {
      expect(runtime.sources.providerRecovery.data).toBeNull();
      expect(runtime.sources.providerRecovery.sampledAt).toBeNull();
      await expect(panel).toContainText("Values remain unknown");
    }
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  }
  await page.getByRole("button", { name: "Sign out" }).click();
  expect((await page.request.get("/api/v1/runtime")).status()).toBe(401);
});

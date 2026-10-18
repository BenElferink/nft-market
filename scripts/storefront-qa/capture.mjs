/** Loopback-only deterministic screenshots and warmed-browser lab vitals.
 * Usage: node scripts/storefront-qa/capture.mjs http://127.0.0.1:44111 /tmp/evidence baseline
 * Lab results describe this fixture/runtime only, never real-user performance.
 */
import { createRequire } from "node:module";
import { mkdir, writeFile } from "node:fs/promises";
const require = createRequire(import.meta.url);
const { chromium } = require("@playwright/test");
const [rawURL, out, stage = "capture", mode = "all"] = process.argv.slice(2);
const base = new URL(rawURL);
if (base.hostname !== "127.0.0.1" || !out || !/^[\w-]+$/.test(stage))
  throw Error("Use a loopback URL, output directory and simple stage name.");
await mkdir(out, { recursive: true });
const browser = await chromium.launch({ headless: true });
const routes = {
  home: "/",
  collection: `/collections/cardano/${"a".repeat(56)}`,
  asset: `/asset/cardano/${"a".repeat(56)}416c706861`,
};
const screenshots = [],
  measurements = [];
async function checkpoint() {
  await writeFile(
    `${out}/${stage}-progress.json`,
    JSON.stringify(
      { stage, url: base.href, screenshots, measurements },
      null,
      2,
    ),
  );
}
async function pageFor(width, theme) {
  const page = await browser.newPage({
    viewport: { width, height: 900 },
    colorScheme: theme,
    reducedMotion: "reduce",
  });
  await page.addInitScript(
    ({ theme }) => {
      localStorage.setItem("aggro_theme", theme);
      window.__qaVitals = { lcp: 0, cls: 0 };
      new PerformanceObserver((list) => {
        for (const entry of list.getEntries()) {
          window.__qaVitals.lcp = entry.startTime;
          window.__qaVitals.lcpTarget = entry.element ? {
            tag: entry.element.tagName,
            testId: entry.element.getAttribute("data-testid"),
            id: entry.element.id,
          } : null;
          window.__qaVitals.lcpLoadTime = entry.loadTime;
          window.__qaVitals.lcpSize = entry.size;
        }
      }).observe({ type: "largest-contentful-paint", buffered: true });
      new PerformanceObserver((list) => {
        for (const entry of list.getEntries())
          if (!entry.hadRecentInput) window.__qaVitals.cls += entry.value;
      }).observe({ type: "layout-shift", buffered: true });
    },
    { theme },
  );
  // Captured public artwork is replaced by deterministic stock-art fallbacks.
  // No third-party media or chain service participates in these lab samples.
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    return ["127.0.0.1", "localhost"].includes(url.hostname) ||
      ["data:", "blob:"].includes(url.protocol)
      ? route.continue()
      : route.abort();
  });
  return page;
}
try {
  // Compile/warm each route before comparisons; exclude first compilation costs.
  for (const path of Object.values(routes)) {
    const page = await pageFor(390, "dark");
    await page.goto(new URL(path, base).href, {
      waitUntil: "domcontentloaded",
      timeout: 90000,
    });
    await page.locator("header[data-ready=true]").waitFor();
    await page.close();
  }
  if (mode !== "perf")
    for (const [name, path] of Object.entries(routes))
      for (const width of [320, 1440])
        for (const theme of ["light", "dark"]) {
          const page = await pageFor(width, theme),
            errors = [];
          page.on("pageerror", (e) => errors.push(e.message));
          await page.goto(new URL(path, base).href, {
            waitUntil: "domcontentloaded",
            timeout: 90000,
          });
          await page.locator("header[data-ready=true]").waitFor();
          await page.evaluate(() => document.fonts.ready);
          await page.waitForTimeout(400);
          await page.addStyleTag({
            content:
              "nextjs-portal,[data-next-badge-root]{display:none!important}",
          });
          const file = `${stage}-${name}-${width}-${theme}.png`;
          await page.screenshot({
            path: `${out}/${file}`,
            fullPage: false,
            timeout: 10000,
            animations: "disabled",
          });
          screenshots.push({
            name,
            path,
            width,
            theme,
            file,
            overflow: await page.evaluate(
              () => document.documentElement.scrollWidth > innerWidth,
            ),
            errors,
          });
          await checkpoint();
          await page.close();
        }
  if (mode !== "screenshots")
    for (const [name, path] of Object.entries(routes))
      for (let run = 1; run <= 5; run++) {
        const page = await pageFor(390, "dark");
        const cdp = await page.context().newCDPSession(page);
        await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
        await cdp.send("Network.emulateNetworkConditions", {
          offline: false,
          latency: 150,
          downloadThroughput: 200000,
          uploadThroughput: 93750,
        });
        await page.goto(new URL(path, base).href, {
          waitUntil: "domcontentloaded",
          timeout: 90000,
        });
        await page.locator("header[data-ready=true]").waitFor();
        await page.waitForTimeout(3000);
        measurements.push({
          name,
          run,
          ...(await page.evaluate(() => ({
            ...window.__qaVitals,
            navigation: performance.getEntriesByType("navigation")[0]?.duration,
          }))),
        });
        await checkpoint();
        await page.close();
      }
  const summary = Object.keys(routes).map((name) => {
    const rows = measurements.filter((row) => row.name === name);
    const median = (key) =>
      rows.length ? rows.map((row) => row[key]).sort((a, b) => a - b)[2] : null;
    return { name, lcpMedianMs: median("lcp"), clsMedian: median("cls") };
  });
  const evidence = {
    stage,
    runtime:
      process.env.QA_CAPTURE_RUNTIME ??
      "unspecified; inspect server startup log",
    url: base.href,
    capturedAt: new Date().toISOString(),
    mode: "compiled local fixture routes, fresh browser contexts; 4x CPU; 150ms RTT; 1.6Mbps download; external media blocked; 390x900 dark; five fresh contexts per route",
    screenshots,
    measurements,
    summary,
  };
  await writeFile(`${out}/${stage}.json`, JSON.stringify(evidence, null, 2));
  console.log(
    JSON.stringify(
      {
        stage,
        summary,
        screenshots: screenshots.length,
        errors: screenshots.filter((row) => row.errors.length || row.overflow),
      },
      null,
      2,
    ),
  );
} finally {
  await browser.close();
}

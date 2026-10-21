import { defineConfig, devices } from "@playwright/test";

const apiPort = Number(process.env.PLAYWRIGHT_COMPOSITION_API_PORT ?? 43260);
const webPort = Number(process.env.PLAYWRIGHT_COMPOSITION_WEB_PORT ?? 43261);
const webURL = `http://127.0.0.1:${webPort}`;
process.env.NFT_MARKET_PRIVATE_COMPOSITION_BROWSER_QA = "true";

export default defineConfig({
  testDir: "./apps/web/e2e",
  testMatch: "composed-venues.spec.ts",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 90_000,
  outputDir: "test-results/composed-venues",
  reporter: [["line"], ["json", { outputFile: "test-results/composed-venues-report.json" }]],
  use: { baseURL: webURL, trace: "retain-on-failure", screenshot: "only-on-failure" },
  webServer: {
    command: "node apps/web/e2e/composed-venues-qa.mjs",
    env: { NFT_MARKET_PRIVATE_COMPOSITION_BROWSER_QA: "true", PLAYWRIGHT_COMPOSITION_API_PORT: String(apiPort), PLAYWRIGHT_COMPOSITION_WEB_PORT: String(webPort) },
    url: webURL,
    reuseExistingServer: false,
    timeout: 120_000,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

import { defineConfig, devices } from "@playwright/test";

const apiPort = Number(process.env.PLAYWRIGHT_STAGED_API_PORT ?? 43240);
const webPort = Number(process.env.PLAYWRIGHT_STAGED_WEB_PORT ?? 43241);
const webURL = `http://127.0.0.1:${webPort}`;
// Only this opt-in config enables the otherwise skipped isolated spec.
process.env.NFT_MARKET_PRIVATE_STAGED_BROWSER_QA = "true";

export default defineConfig({
  testDir: "./apps/web/e2e",
  testMatch: "staged-venues.spec.ts",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 90_000,
  outputDir: "test-results/staged-venues",
  reporter: [["line"], ["json", { outputFile: "test-results/staged-venues-report.json" }]],
  use: { baseURL: webURL, trace: "retain-on-failure", screenshot: "only-on-failure" },
  webServer: {
    command: "node apps/web/e2e/staged-venues-qa.mjs",
    env: { NFT_MARKET_PRIVATE_STAGED_BROWSER_QA: "true", PLAYWRIGHT_STAGED_API_PORT: String(apiPort), PLAYWRIGHT_STAGED_WEB_PORT: String(webPort) },
    url: webURL,
    reuseExistingServer: false,
    timeout: 120_000,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

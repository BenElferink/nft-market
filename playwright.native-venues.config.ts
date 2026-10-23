import { defineConfig, devices } from "@playwright/test";
const apiPort = Number(process.env.PLAYWRIGHT_API_PORT ?? 43310), webPort = Number(process.env.PLAYWRIGHT_PUBLIC_WEB_PORT ?? 43311);
const production = process.env.NFT_MARKET_PRIVATE_VENUE_QA_PRODUCTION === "true";
const env = { NFT_MARKET_PRIVATE_VENUE_QA_PRODUCTION: String(production), NFT_MARKET_PRIVATE_NATIVE_VALUE_QA: "true", NFT_MARKET_PRIVATE_VENUE_BROWSER_QA: "true", PLAYWRIGHT_API_PORT: String(apiPort), PLAYWRIGHT_PUBLIC_WEB_PORT: String(webPort) };
export default defineConfig({
  testDir: "./apps/web/e2e", testMatch: ["native-venues.spec.ts", "complete-value-venues.spec.ts"], workers: 1, retries: 0, timeout: 180_000,
  outputDir: "test-results/native-venues", reporter: [["line"], ["json", { outputFile: "test-results/native-venues-report.json" }]],
  expect: { timeout: 15_000 },
  use: { actionTimeout: 15_000, navigationTimeout: 45_000, baseURL: `http://127.0.0.1:${webPort}`, trace: "retain-on-failure", screenshot: "only-on-failure" },
  webServer: [
    { command: "node apps/web/e2e/public-api-fixture.mjs", env, url: `http://127.0.0.1:${apiPort}/healthz`, reuseExistingServer: false, timeout: 30_000 },
    { command: "node --max-old-space-size=4096 apps/web/e2e/foreign-venues-qa.mjs", env, url: `http://127.0.0.1:${webPort}`, reuseExistingServer: false, timeout: production ? 300_000 : 120_000 },
  ],
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

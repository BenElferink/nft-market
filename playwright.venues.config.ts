import { defineConfig, devices } from "@playwright/test";

const apiPort = Number(process.env.PLAYWRIGHT_API_PORT ?? 43210);
const webPort = Number(process.env.PLAYWRIGHT_PUBLIC_WEB_PORT ?? 43211);
const apiURL = `http://127.0.0.1:${apiPort}`;
const webURL = `http://127.0.0.1:${webPort}`;
const go = process.env.GO_TEST_BINARY ?? "go";
const goCommand = `'${go.replaceAll("'", "'\"'\"'")}'`;
const privateEnvironment = {
  NFT_MARKET_PRIVATE_BROWSER_QA: "true",
  NFT_MARKET_PRIVATE_VENUE_BROWSER_QA: "true",
  PLAYWRIGHT_API_PORT: String(apiPort),
  PLAYWRIGHT_PUBLIC_WEB_PORT: String(webPort),
};

export default defineConfig({
  testDir: "./apps/web/e2e",
  testMatch: "foreign-venues.spec.ts",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 90_000,
  outputDir: "test-results/foreign-venues",
  reporter: [["line"], ["json", { outputFile: "test-results/foreign-venues-report.json" }]],
  use: { baseURL: webURL, trace: "retain-on-failure", screenshot: "only-on-failure" },
  webServer: [
    {
      command: `${goCommand} -C backend test -race ./internal/api -run '^TestPublicCatalogBrowserQA$' -count=1 -timeout=20m`,
      env: privateEnvironment,
      url: `${apiURL}/health/ready`,
      reuseExistingServer: false,
      timeout: 120_000,
    },
    {
      command: "node apps/web/e2e/foreign-venues-qa.mjs",
      env: privateEnvironment,
      url: webURL,
      reuseExistingServer: false,
      timeout: 120_000,
    },
  ],
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

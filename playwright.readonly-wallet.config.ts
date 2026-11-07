import { defineConfig, devices } from "@playwright/test";
const apiPort = Number(process.env.READONLY_QA_API_PORT ?? 45130);
const webPort = Number(process.env.READONLY_QA_WEB_PORT ?? 45131);
const api = `http://127.0.0.1:${apiPort}`;
const go = process.env.GO_TEST_BINARY ?? "go";
const goCommand = `'${go.replaceAll("'", "'\"'\"'")}'`;
export default defineConfig({
  testDir: "./apps/web/readonly-e2e", workers: 1, retries: 0, timeout: 60_000,
  forbidOnly: Boolean(process.env.CI),
  use: { baseURL: `http://127.0.0.1:${webPort}`, trace: "retain-on-failure", screenshot: "only-on-failure" },
  webServer: [
    { name: "Read-only Go API fixture", stdout: "pipe", stderr: "pipe",
      command: `${goCommand} -C backend test -race ./internal/api -run '^TestPublicCatalogBrowserQA$' -count=1 -timeout=15m`,
      env: { NFT_MARKET_PRIVATE_BROWSER_QA: "true", NFT_MARKET_READONLY_WALLET_QA: "true", PLAYWRIGHT_API_PORT: String(apiPort), PLAYWRIGHT_PUBLIC_WEB_PORT: String(webPort) },
      url: `${api}/health/ready`, reuseExistingServer: false, timeout: 60_000 },
    { name: "Read-only storefront fixture", stdout: "pipe", stderr: "pipe",
      command: "node scripts/storefront-qa/run.mjs", env: { AGGRO_STOREFRONT_QA: "1", AGGRO_READONLY_QA_API_URL: api, QA_WEB_PORT: String(webPort) },
      url: `http://127.0.0.1:${webPort}`, reuseExistingServer: false, timeout: 240_000 },
  ],
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

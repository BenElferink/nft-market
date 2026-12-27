import { defineConfig, devices } from "@playwright/test";

const apiPort = Number(process.env.PLAYWRIGHT_API_PORT ?? 43110);
const webPort = Number(process.env.PLAYWRIGHT_PUBLIC_WEB_PORT ?? 43111);
const apiURL = `http://127.0.0.1:${apiPort}`;
const webURL = `http://127.0.0.1:${webPort}`;
const go = process.env.GO_TEST_BINARY ?? "go";
const goCommand = `'${go.replaceAll("'", "'\"'\"'")}'`;

export default defineConfig({
  testDir: "./apps/web/e2e",
  testMatch: "public-api.spec.ts",
  fullyParallel: false,
  workers: 1,
  timeout: 60_000,
  use: { baseURL: webURL, trace: "retain-on-failure", screenshot: "on" },
  webServer: [
    {
      command: `${goCommand} -C backend test -race ./internal/api -run '^TestPublicCatalogBrowserQA$' -count=1 -timeout=20m`,
      env: { NFT_MARKET_PRIVATE_BROWSER_QA: "true", PLAYWRIGHT_API_PORT: String(apiPort), PLAYWRIGHT_PUBLIC_WEB_PORT: String(webPort) },
      url: `${apiURL}/health/ready`, reuseExistingServer: false, timeout: 60_000,
    },
    {
      command: `bun run --cwd apps/web dev --hostname 127.0.0.1 --port ${webPort}`,
      env: { NEXT_PUBLIC_NETWORK: "mainnet", NEXT_PUBLIC_API_URL: apiURL },
      url: webURL, reuseExistingServer: false, timeout: 120_000,
    },
  ],
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

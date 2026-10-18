import { defineConfig, devices } from "@playwright/test";
import path from "node:path";
const port = Number(process.env.CONSOLE_BROWSER_PORT ?? 18121);
const baseURL = `http://127.0.0.1:${port}`;
const go = process.env.GO_TEST_BINARY ?? "go";
const goCommand = `'${go.replaceAll("'", "'\"'\"'")}'`;
export default defineConfig({
  testDir: "./apps/console/e2e",
  fullyParallel: false,
  workers: 1,
  timeout: 45_000,
  use: { baseURL, trace: "retain-on-failure", screenshot: "only-on-failure" },
  webServer: {
    command: `pnpm --filter @aggro/console build && ${goCommand} -C backend test ./internal/admin -run '^TestConsoleBrowserQA$' -count=1 -timeout=15m`,
    env: {
      NFT_MARKET_CONSOLE_BROWSER_QA: "true",
      CONSOLE_BROWSER_PORT: String(port),
      CONSOLE_ASSET_DIR: path.resolve("apps/console/dist"),
    },
    url: `${baseURL}/health/ready`,
    reuseExistingServer: false,
    timeout: 120_000,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

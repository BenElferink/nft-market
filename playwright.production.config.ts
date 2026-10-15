import { defineConfig, devices } from "@playwright/test";
const port = Number(process.env.PLAYWRIGHT_PRODUCTION_PORT ?? 43112);
const url = `http://127.0.0.1:${port}`;
export default defineConfig({
  testDir: "./apps/web/production-e2e",
  workers: 1,
  forbidOnly: Boolean(process.env.CI),
  timeout: 60_000,
  use: { baseURL: url, trace: "retain-on-failure" },
  webServer: {
    command: `pnpm build && pnpm --filter web start --hostname 127.0.0.1 --port ${port}`,
    env: { NEXT_PUBLIC_NETWORK: "mainnet", NEXT_PUBLIC_API_URL: "http://127.0.0.1:9" },
    url, reuseExistingServer: false, timeout: 120_000,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

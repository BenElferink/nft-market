import { defineConfig, devices } from "@playwright/test";

const apiPort = Number(process.env.PLAYWRIGHT_API_PORT ?? 43110);
const webPort = Number(process.env.PLAYWRIGHT_PUBLIC_WEB_PORT ?? 43111);
const apiURL = `http://127.0.0.1:${apiPort}`;
const webURL = `http://127.0.0.1:${webPort}`;

export default defineConfig({
  testDir: "./apps/web/e2e",
  fullyParallel: false,
  // Outage, media, and pagination specs mutate the shared API fixture.
  workers: 1,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 1 : 0,
  timeout: 60_000,
  use: { baseURL: webURL, trace: "retain-on-failure" },
  webServer: [
    { command: "node apps/web/e2e/public-api-fixture.mjs", env: { PLAYWRIGHT_API_PORT: String(apiPort) }, url: `${apiURL}/healthz`, reuseExistingServer: false, timeout: 30_000 },
    { command: `pnpm build && pnpm --filter web start --hostname 127.0.0.1 --port ${webPort}`, env: { NEXT_PUBLIC_NETWORK: "mainnet", NEXT_PUBLIC_API_URL: apiURL }, url: webURL, reuseExistingServer: false, timeout: 180_000 },
  ],
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

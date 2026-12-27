import { defineConfig, devices } from "@playwright/test";
const port = Number(process.env.PLAYWRIGHT_PRODUCTION_PORT ?? 43112);
const url = `http://127.0.0.1:${port}`;
// CI builds in the same job; local runs still build from source by default.
const build = process.env.PLAYWRIGHT_PRODUCTION_SKIP_BUILD === "1" ? "" : "bun run build && ";
export default defineConfig({
  testDir: "./apps/web/production-e2e",
  workers: 1,
  forbidOnly: Boolean(process.env.CI),
  timeout: 60_000,
  use: { baseURL: url, trace: "retain-on-failure" },
  webServer: {
    command: `${build}bun run --cwd apps/web start --hostname 127.0.0.1 --port ${port}`,
    env: { NEXT_PUBLIC_NETWORK: "mainnet", NEXT_PUBLIC_API_URL: "http://127.0.0.1:9" },
    url, reuseExistingServer: false, timeout: 120_000,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

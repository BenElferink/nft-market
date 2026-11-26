import { defineConfig, devices } from "@playwright/test";
const webPort = Number(process.env.QA_WEB_PORT ?? 44112);
export default defineConfig({
  reporter:[["line"],["json",{outputFile:process.env.QA_REPORT_PATH??"test-results/storefront-experience-report.json"}]],
  testDir: "./apps/web/e2e",
  testMatch: ["storefront-experience.spec.ts", "favorites-window-feed.spec.ts"],
  fullyParallel: false,
  workers: 1,
  timeout: 90_000,
  forbidOnly: Boolean(process.env.CI),
  retries: 0,
  outputDir: "test-results/storefront-experience",
  use: {
    baseURL: `http://127.0.0.1:${webPort}`,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  webServer: {
    command: "AGGRO_STOREFRONT_QA=1 node scripts/storefront-qa/run.mjs",
    url: `http://127.0.0.1:${webPort}`,
    reuseExistingServer: !process.env.CI,
    timeout: 240_000,
  },
  projects: [
    {name:"chromium",use:{...devices["Desktop Chrome"]}},
    ...(process.env.QA_WEBKIT==="1"?[{name:"webkit",use:{...devices["Desktop Safari"]}}]:[]),
  ],
});

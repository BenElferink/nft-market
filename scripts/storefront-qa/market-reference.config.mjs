import { defineConfig, devices } from "@playwright/test";
const evidence = process.env.QA_EVIDENCE_DIR ?? "/private/tmp/aggro-market-reference-evidence";
// The parent workflow starts the isolated snapshot explicitly after edits settle.
export default defineConfig({
  testDir: "../../apps/web/e2e",
  testMatch: "market-reference.spec.ts",
  workers: 1,
  fullyParallel: false,
  timeout: 90_000,
  retries: 0,
  outputDir: `${evidence}/test-output`,
  reporter: [["line"], ["json", { outputFile: `${evidence}/report.json` }]],
  use: { baseURL: `http://127.0.0.1:${process.env.QA_WEB_PORT ?? 44112}`, trace: "retain-on-failure", screenshot: "only-on-failure" },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

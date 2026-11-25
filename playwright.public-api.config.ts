import { defineConfig, devices } from "@playwright/test";

const apiPort = Number(process.env.PLAYWRIGHT_API_PORT ?? 43110);
const webPort = Number(process.env.PLAYWRIGHT_PUBLIC_WEB_PORT ?? 43111);
const apiURL = `http://127.0.0.1:${apiPort}`;
const webURL = `http://127.0.0.1:${webPort}`;
const existingWebURL = process.env.PLAYWRIGHT_EXISTING_WEB_URL;
const productionRuntime = process.env.PLAYWRIGHT_PUBLIC_RUNTIME !== "development";
if (
  existingWebURL &&
  !["127.0.0.1", "localhost"].includes(new URL(existingWebURL).hostname)
) {
  throw new Error(
    "Existing fixture browser tests require a loopback storefront URL.",
  );
}

export default defineConfig({
  testDir: "./apps/web/e2e",
  // These suites have named configs for their private routes, wallets or Go API.
  // Keep them runnable there; the ordinary fixture app cannot satisfy them.
  testIgnore: [
    "**/storefront-experience.spec.ts",
    "**/favorites-window-feed.spec.ts",
    "**/market-reference.spec.ts",
    "**/foreign-venues.spec.ts",
    "**/native-venues.spec.ts",
    "**/complete-value-venues.spec.ts",
    "**/composed-venues.spec.ts",
    "**/staged-venues.spec.ts",
  ],
  fullyParallel: false,
  // Outage, media, and pagination specs mutate the shared API fixture.
  workers: 1,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 1 : 0,
  timeout: 60_000,
  use: { baseURL: existingWebURL ?? webURL, trace: "retain-on-failure" },
  webServer: existingWebURL
    ? undefined
    : [
        {
          command: "node apps/web/e2e/public-api-fixture.mjs",
          env: { PLAYWRIGHT_API_PORT: String(apiPort) },
          url: `${apiURL}/healthz`,
          reuseExistingServer: false,
          timeout: 30_000,
        },
        {
          command: productionRuntime
            ? `pnpm --filter web exec next build --webpack && pnpm --filter web exec next start --hostname 127.0.0.1 --port ${webPort}`
            : `pnpm --filter web exec next dev --webpack --hostname 127.0.0.1 --port ${webPort}`,
          env: { NEXT_PUBLIC_NETWORK: "mainnet", NEXT_PUBLIC_API_URL: apiURL },
          url: webURL,
          reuseExistingServer: false,
          timeout: productionRuntime ? 240_000 : 120_000,
        },
      ],
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});

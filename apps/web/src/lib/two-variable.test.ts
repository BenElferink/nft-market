// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const requestHeaders = vi.hoisted(() => vi.fn());
vi.mock("next/headers", () => ({ headers: requestHeaders }));

beforeEach(() => {
  vi.resetModules();
  for (const name of [
    "DATABASE_URL", "DATABASE_SSL_CA", "DATABASE_SSL_SERVERNAME", "KUPO_URL", "KUPO_API_KEY",
    "OGMIOS_URL", "OGMIOS_API_KEY", "BLOCKFROST_PROJECT_ID", "BLOCKFROST_PROJECT_ID_MAINNET",
    "BLOCKFROST_PROJECT_ID_PREVIEW", "BLOCKFROST_PROJECT_ID_PREPROD", "NEXT_PUBLIC_BLOCKFROST_PROJECT_ID",
    "NEXT_PUBLIC_REGISTRY_SEED_MAINNET", "NEXT_PUBLIC_REGISTRY_SEED_PREVIEW", "NEXT_PUBLIC_REGISTRY_SEED_PREPROD",
    "NEXT_PUBLIC_MEDIA_ORIGIN", "NEXT_PUBLIC_SITE_URL", "ADA_USD_RATE", "NEXT_PUBLIC_ADA_USD_RATE",
  ]) vi.stubEnv(name, undefined);
  vi.stubEnv("NODE_ENV", "production");
  vi.stubEnv("NEXT_PUBLIC_NETWORK", "mainnet");
  vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.qa.example");
  requestHeaders.mockResolvedValue(new Headers({ "x-forwarded-host": "evil.example", "x-forwarded-proto": "http" }));
});
afterEach(() => { vi.unstubAllEnvs(); vi.unstubAllGlobals(); });

describe("storefront configuration with only the network and public API URL", () => {
  it("loads catalog data without database, provider, media, or registry-seed environment variables", async () => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => new Response('{"listings":[],"offers":[],"collections":[],"sales":[]}', { headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    const { publicAPI, PUBLIC_API_ORIGIN } = await import("./public-api");
    await expect(publicAPI.home()).resolves.toMatchObject({ listings: [], collections: [] });
    expect(PUBLIC_API_ORIGIN).toBe("https://api.qa.example");
    expect(String(fetcher.mock.calls[0][0])).toBe("https://api.qa.example/home");
    const headers = new Headers(fetcher.mock.calls[0][1]?.headers);
    expect(headers.has("project_id")).toBe(false);
    expect(headers.has("dmtr-api-key")).toBe(false);
    expect(headers.has("authorization")).toBe(false);
  });

  it("uses the trusted production canonical origin without requiring another Vercel variable", async () => {
    const { siteOrigin, siteUrl } = await import("./site");
    await expect(siteOrigin()).resolves.toBe("https://aggro.pro");
    await expect(siteUrl("/collections")).resolves.toBe("https://aggro.pro/collections");
  });
});

import { afterEach, describe, expect, it, vi } from "vitest";
import { SITE_DESCRIPTION, SITE_HEADLINE, SITE_NAME } from "@aggro/types";
import { pageMetadata, siteOrigin, siteUrl, STOREFRONT_ORIGIN } from "./site";

const requestHeaders = vi.hoisted(() => vi.fn());
vi.mock("next/headers", () => ({ headers: requestHeaders }));
afterEach(() => { vi.unstubAllEnvs(); requestHeaders.mockReset(); });

describe("site metadata", () => {
  it("brands titles and keeps the public description", async () => {
    expect(await siteOrigin()).toBe(STOREFRONT_ORIGIN);
    expect(await siteUrl("/collections")).toMatch(/\/collections$/);
    const home = await pageMetadata({});
    expect(home.description).toBe(SITE_DESCRIPTION);
    expect(home.openGraph?.title).toBe(`${SITE_NAME} • ${SITE_HEADLINE}`);
    const asset = await pageMetadata({ title: "Alpha", path: "/asset/u" });
    expect(asset.title).toBe("Alpha");
    expect(asset.openGraph?.title).toBe(`Alpha • ${SITE_NAME}`);
    expect(asset.twitter?.card).toBe("summary_large_image");
    const collections = await pageMetadata({ title: "Collections", path: "/collections" });
    expect(collections.twitter?.card).toBe("summary_large_image");
    expect(collections.twitter?.images).toBeUndefined();
  });

  it("keeps canonical URLs fixed when deployment variables or forwarded hosts are untrusted", async () => {
    vi.stubEnv("NEXT_PUBLIC_SITE_URL", "https://evil.example");
    vi.stubEnv("VERCEL_URL", "evil.example");
    vi.stubEnv("VERCEL_PROJECT_PRODUCTION_URL", "evil.example");
    requestHeaders.mockResolvedValue(new Headers({ host: "evil.example", "x-forwarded-host": "evil.example", "x-forwarded-proto": "http" }));
    expect(await siteOrigin()).toBe("https://aggro.pro");
    expect(await siteUrl("/collections")).toBe("https://aggro.pro/collections");
    expect((await pageMetadata({ title: "Collections", path: "/collections" })).alternates?.canonical).toBe("https://aggro.pro/collections");
    expect(requestHeaders).not.toHaveBeenCalled();
  });
});

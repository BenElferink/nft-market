import { describe, expect, it } from "vitest";
import { SITE_DESCRIPTION, SITE_HEADLINE, SITE_NAME } from "@aggro/types";
import { pageMetadata, resolveSiteOrigin, siteOrigin, siteUrl } from "./site";

describe("site metadata", () => {
  it("brands titles and keeps the public description", async () => {
    expect(await siteOrigin()).toBe("http://localhost:3000");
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

  it("ignores a forwarded host that is not this deployment", () => {
    expect(
      resolveSiteOrigin({
        host: "evil.example",
        proto: "https",
        configured: "https://aggro.market",
      }),
    ).toBe("https://aggro.market");
    expect(resolveSiteOrigin({ host: "evil.example", proto: "https" })).toBe("http://localhost:3000");
    expect(resolveSiteOrigin({ host: "localhost:3000", proto: "http" })).toBe("http://localhost:3000");
  });
});

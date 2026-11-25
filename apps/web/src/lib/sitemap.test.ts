import { beforeEach, expect, it, vi } from "vitest";
vi.mock("@/lib/public-api", () => ({ publicAPI: { sitemapRanges: vi.fn(), sitemapPage: vi.fn() } }));
import { publicAPI } from "@/lib/public-api";
import { sitemapIndex, sitemapPage } from "./sitemap";
const policy = "a".repeat(56);
beforeEach(() => vi.resetAllMocks());
function locations(body: string) {
  const document = new DOMParser().parseFromString(body, "application/xml");
  expect(document.querySelector("parsererror")).toBeNull();
  return [...document.querySelectorAll("loc")].map(element => element.textContent!);
}
it("publishes a sitemap index with escaped key ranges on the trusted origin", async () => {
  vi.mocked(publicAPI.sitemapRanges).mockResolvedValue({ ranges: [{ after: "", through: `asset:${policy}ff` }] });
  const response = await sitemapIndex();
  expect(response.status).toBe(200);
  const body = await response.text();
  expect(body).toContain("<sitemapindex");
  expect(body).toContain("&amp;");
  const urls = locations(body);
  expect(urls).toHaveLength(2);
  expect(urls.every(url => url.startsWith("https://aggro.pro/"))).toBe(true);
  expect(new URL(urls[1]).searchParams.get("through")).toBe(`asset:${policy}ff`);
});
it("renders every page entry beyond the old 500 cap, preserving unique canonical URLs", async () => {
  const entries = [{ key: `collection:${policy}` }, ...Array.from({ length: 501 }, (_, i) => ({ key: `asset:${policy}${i.toString(16).padStart(4, "0")}` }))];
  vi.mocked(publicAPI.sitemapPage).mockResolvedValue({ entries });
  const response = await sitemapPage(new Request(`https://untrusted.example/sitemap-page.xml?after=&through=asset:${policy}ffff`));
  const urls = locations(await response.text());
  expect(urls).toHaveLength(502);
  expect(new Set(urls).size).toBe(502);
  expect(urls[0]).toBe(`https://aggro.pro/collections/cardano/${policy}`);
  expect(urls[501]).toBe(`https://aggro.pro/asset/cardano/${policy}01f4`);
  expect(publicAPI.sitemapPage).toHaveBeenCalledWith(expect.objectContaining({ query: { after: "", through: `asset:${policy}ffff` } }));
});
it("keeps the static page in the index when the ranges lookup fails", async () => {
  vi.mocked(publicAPI.sitemapRanges).mockRejectedValue(new Error("outage"));
  const response = await sitemapIndex();
  expect(response.status).toBe(200);
  expect(locations(await response.text())).toEqual(["https://aggro.pro/sitemap-page.xml?static=1"]);
});
it("never publishes a partial page on backend failure", async () => {
  vi.mocked(publicAPI.sitemapPage).mockRejectedValue(new Error("outage"));
  const response = await sitemapPage(new Request("https://aggro.pro/sitemap-page.xml?through=x"));
  expect(response.status).toBe(503);
  expect(response.headers.get("Cache-Control")).toBe("no-store");
  expect(response.headers.get("Retry-After")).toBe("60");
});
it("rejects malformed backend keys and serves static paths without a backend read", async () => {
  vi.mocked(publicAPI.sitemapPage).mockResolvedValue({ entries: [{ key: "asset:<script>" }] });
  expect((await sitemapPage(new Request("https://aggro.pro/sitemap-page.xml?through=x"))).status).toBe(503);
  vi.mocked(publicAPI.sitemapPage).mockClear();
  const response = await sitemapPage(new Request("https://aggro.pro/sitemap-page.xml?static=1"));
  expect(locations(await response.text())).toEqual(["https://aggro.pro/", "https://aggro.pro/collections", "https://aggro.pro/protocol", "https://aggro.pro/privacy", "https://aggro.pro/terms"]);
  expect(publicAPI.sitemapPage).not.toHaveBeenCalled();
});

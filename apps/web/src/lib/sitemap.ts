import { publicAPI } from "@/lib/public-api";
import { pathOnOrigin, siteOrigin } from "@/lib/site";

const preamble = '<?xml version="1.0" encoding="UTF-8"?>';
const namespace = 'xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"';
function escapeXML(value: string): string {
  return value.replace(/[&<>"']/g, character => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&apos;" })[character]!);
}
function xml(body: string): Response {
  return new Response(preamble + body, { headers: { "Content-Type": "application/xml; charset=utf-8", "Cache-Control": "public, max-age=60" } });
}
function unavailable(): Response {
  return new Response("Sitemap temporarily unavailable. Retry shortly.", { status: 503, headers: { "Cache-Control": "no-store", "Retry-After": "60" } });
}
export async function sitemapIndex(): Promise<Response> {
  try {
    const origin = await siteOrigin();
    // The static page needs no API; a failed ranges lookup must not take it down.
    const ranges = await publicAPI.sitemapRanges({ deadlineMs: 5000 }).then(({ ranges }) => ranges, () => []);
    const urls = [pathOnOrigin(origin, "/sitemap-page.xml?static=1"), ...ranges.map(range => {
      const query = new URLSearchParams(range);
      return pathOnOrigin(origin, `/sitemap-page.xml?${query}`);
    })];
    return xml(`<sitemapindex ${namespace}>${urls.map(url => `<sitemap><loc>${escapeXML(url)}</loc></sitemap>`).join("")}</sitemapindex>`);
  } catch { return unavailable(); }
}
export async function sitemapPage(request: Request): Promise<Response> {
  const query = new URL(request.url).searchParams;
  try {
    const origin = await siteOrigin();
    let paths: string[];
    if (query.get("static") === "1") paths = ["/", "/collections", "/protocol", "/privacy", "/terms"];
    else {
      const { entries } = await publicAPI.sitemapPage({ query: { after: query.get("after") ?? "", through: query.get("through") ?? "" }, deadlineMs: 5000 });
      paths = entries.map(({ key }) => {
        if (/^collection:[0-9a-f]{56}$/.test(key)) return `/collections/cardano/${key.slice(11)}`;
        if (/^asset:[0-9a-f]{56}(?:[0-9a-f]{2}){0,32}$/.test(key)) return `/asset/cardano/${key.slice(6)}`;
        throw new Error("Invalid sitemap entry.");
      });
    }
    return xml(`<urlset ${namespace}>${paths.map(path => `<url><loc>${escapeXML(pathOnOrigin(origin, path))}</loc></url>`).join("")}</urlset>`);
  } catch { return unavailable(); }
}

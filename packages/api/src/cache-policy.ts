// Generated from backend/internal/api/cache-policy.json. Run pnpm api:generate; do not edit.
export const publicReadCachePolicySHA256 = "5c958fb95363c148d40d40b2d26e9cd43f94d9a11d07398472b1b4eaba09dd7c";
export const publicReadCacheTTLs: Readonly<Record<string, number>> = Object.freeze({
  "GET /home": 5,
  "GET /listings/page": 5,
  "GET /sales/page": 5,
  "GET /listings": 5,
  "GET /offers": 5,
  "GET /collections": 5,
  "GET /collections/{chain}/{policy}": 5,
  "GET /collections/{chain}/{policy}/desk": 5,
  "GET /collections/{chain}/{policy}/mint-image": 60,
  "GET /assets/{chain}/{unit}": 5,
  "GET /activity": 5,
  "GET /activity/page": 5,
  "GET /search": 5,
  "GET /sitemap/ranges": 60,
  "GET /sitemap/page": 60
});

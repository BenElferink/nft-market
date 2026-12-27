// Generated from backend/internal/api/cache-policy.json. Run bun run api:generate; do not edit.
export const publicReadCachePolicySHA256 = "27bee96ac085a30ff0d66b62c40a1aea51ffe3992951c05752da32caedeaf381";
export const publicReadCacheTTLs: Readonly<Record<string, number>> = Object.freeze({
  "GET /home": 5,
  "GET /protocol": 5,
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

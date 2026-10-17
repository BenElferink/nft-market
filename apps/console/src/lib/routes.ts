import type { SeriesRange } from "@/lib/types";

const RANGES = new Set<SeriesRange>(["1h", "24h", "7d"]);

export type ConsoleRoute =
  | { name: "cluster"; range: SeriesRange }
  | { name: "login" }
  | { name: "indexers" }
  | { name: "policy"; policy: string }
  | { name: "market"; address: string }
  | { name: "errors"; pipeline: string; state: string }
  | { name: "unknown" };

function decodeSegment(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

export function parseRoute(pathname: string, search: string): ConsoleRoute {
  const trimmed = pathname.length > 1 && pathname.endsWith("/") ? pathname.slice(0, -1) : pathname;
  const params = new URLSearchParams(search.startsWith("?") ? search.slice(1) : search);
  const segments = trimmed.split("/").filter(Boolean).map(decodeSegment);

  if (segments.length === 0) {
    const range = params.get("range");
    return { name: "cluster", range: range != null && RANGES.has(range as SeriesRange) ? (range as SeriesRange) : "1h" };
  }
  if (segments.length === 1 && segments[0] === "login") return { name: "login" };
  if (segments.length === 1 && segments[0] === "indexers") return { name: "indexers" };
  if (segments[0] === "indexers" && segments[1] === "chain" && segments[2] === "policies" && segments.length >= 4) {
    const policy = segments.slice(3).join("/");
    return policy ? { name: "policy", policy } : { name: "unknown" };
  }
  if (segments[0] === "indexers" && segments[1] === "market" && segments.length >= 3) {
    const address = segments.slice(2).join("/");
    return address ? { name: "market", address } : { name: "unknown" };
  }
  if (segments.length === 1 && segments[0] === "errors") {
    return {
      name: "errors",
      pipeline: params.get("pipeline") ?? "",
      state: params.get("state") ?? "",
    };
  }
  return { name: "unknown" };
}

export function routeTitle(route: ConsoleRoute): string {
  switch (route.name) {
    case "cluster":
      return "Cluster";
    case "login":
      return "Sign in";
    case "indexers":
      return "Indexers";
    case "policy":
      return `Policy ${route.policy}`;
    case "market":
      return `Venue ${route.address}`;
    case "errors":
      return "Errors";
    default:
      return "Not found";
  }
}

export function consoleHref(pathname: string, query?: Record<string, string | null | undefined>): string {
  const normalized = pathname === "/" ? "/" : pathname.endsWith("/") ? pathname : `${pathname}/`;
  const params = new URLSearchParams();
  if (query) {
    for (const [key, value] of Object.entries(query)) {
      if (value) params.set(key, value);
    }
  }
  const search = params.toString();
  return search ? `${normalized}?${search}` : normalized;
}

export function safePathSegment(value: string): string | null {
  if (!value || /[\u0000-\u001f\u007f\\/?#]/.test(value) || value.includes("..") || value === ".") return null;
  return encodeURIComponent(value);
}

export function policyHref(policy: string): string | null {
  const segment = safePathSegment(policy);
  if (!segment) return null;
  return `/indexers/chain/policies/${segment}/`;
}

export function marketHref(address: string): string | null {
  const segment = safePathSegment(address);
  if (!segment) return null;
  return `/indexers/market/${segment}/`;
}

export function policyApiPath(policy: string): string | null {
  const segment = safePathSegment(policy);
  if (!segment) return null;
  return `/api/indexers/chain/policies/${segment}`;
}

export function marketApiPath(address: string): string | null {
  const segment = safePathSegment(address);
  if (!segment) return null;
  return `/api/indexers/market/addresses/${segment}`;
}

export function policiesPath(cursor: string | null): string {
  if (!cursor) return "/api/indexers/chain/policies";
  return `/api/indexers/chain/policies?cursor=${encodeURIComponent(cursor)}`;
}

export function seriesPath(range: SeriesRange): string {
  return `/api/cluster/series?range=${range}`;
}

export function errorsPath(pipeline: string, state: string): string {
  const params = new URLSearchParams();
  if (pipeline) params.set("pipeline", pipeline);
  if (state) params.set("state", state);
  const search = params.toString();
  return search ? `/api/indexers/errors?${search}` : "/api/indexers/errors";
}

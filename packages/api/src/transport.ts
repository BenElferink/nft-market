import { publicReadCacheTTLs } from "./cache-policy.ts";

export type RequestOptions = {
  signal?: AbortSignal;
  cache?: RequestCache;
  /** Retained for source compatibility; HTTP freshness owns caching. Next's
   * persistent stale-on-error cache is deliberately not enabled by this client. */
  next?: { revalidate?: number; tags?: string[] };
  deadlineMs?: number;
  /** Sees the response (status and headers) before its body is read; it cannot alter it. */
  onResponse?: (response: Response) => void;
};
export type TransportInput = RequestOptions & {
  path?: object;
  query?: object;
  headers?: object;
  body?: unknown;
};
export class APIError extends Error {
  constructor(public readonly status: number, message: string) { super(message); this.name = "APIError"; }
}
export function createTransport(base: string, options: RequestOptions & { fetcher?: typeof fetch } = {}) {
  const origin = new URL(base);
  if (origin.username || origin.password || origin.search || origin.hash || origin.pathname !== "/" ||
      (origin.protocol !== "https:" && !(origin.protocol === "http:" && ["localhost", "127.0.0.1", "[::1]"].includes(origin.hostname)))) {
    throw new Error("Public API URL must be an HTTPS origin (or local HTTP for development).");
  }
  return async function request<T>(method: string, path: string, input: TransportInput = {}): Promise<T> {
    const sharedRoute = method === "GET" && publicReadCacheTTLs[`${method} ${path}`] !== undefined;
    for (const [key, value] of Object.entries(input.path ?? {})) path = path.replace(`{${key}}`, encodeURIComponent(String(value)));
    if (path.includes("{") || !path.startsWith("/")) throw new Error("Missing API path parameter.");
    const url = new URL(path, origin);
    for (const [key, value] of Object.entries(input.query ?? {})) if (value !== undefined && value !== null) url.searchParams.set(key, String(value));
    const headers = new Headers(input.headers as HeadersInit | undefined);
    headers.set("Accept", "application/json");
    let body: BodyInit | undefined;
    if (input.body instanceof FormData) body = input.body;
    else if (input.body !== undefined) { body = JSON.stringify(input.body); headers.set("Content-Type", "application/json"); }
    // Some CIP-30 webviews lack AbortSignal.any/timeout. Own the timer and
    // listeners so cancellation remains bounded and no listeners survive a read.
    const controller = new AbortController();
    const sources = [...new Set([input.signal, options.signal].filter((signal): signal is AbortSignal => Boolean(signal)))];
    const abort = (event: Event) => controller.abort((event.target as AbortSignal).reason);
    for (const source of sources) {
      if (source.aborted) controller.abort(source.reason);
      else source.addEventListener("abort", abort, { once: true });
    }
    const timer = setTimeout(() => controller.abort(new DOMException("Public API request timed out.", "TimeoutError")), input.deadlineMs ?? options.deadlineMs ?? 12_000);
    const signal = controller.signal;
    try {
      const anonymous = sharedRoute && !headers.has("cookie") && !headers.has("authorization") &&
        !url.searchParams.has("ownership") && body === undefined;
      const requestedCache = input.cache ?? options.cache;
      // Let shared HTTP caches obey the origin's hard expiry. Persistent Next
      // revalidation can serve stale on failure; force-cache can retain critical
      // wallet/config reads, so neither is forwarded through this boundary.
      const cache = anonymous ? (requestedCache === "no-store" || requestedCache === "reload" || requestedCache === "no-cache" ? requestedCache : "default") : "no-store";
      const response = await (options.fetcher ?? fetch)(url, {
        method, headers, body, signal, cache, ...(anonymous ? { credentials: "omit" } : {}),
      } as RequestInit);
      input.onResponse?.(response);
      const reader = response.body?.getReader();
      if (!reader) throw new APIError(response.status, "Public API returned an empty response.");
      const chunks: Uint8Array[] = []; let size = 0;
      try {
        while (true) { const { value, done } = await reader.read(); if (done) break; size += value.byteLength; if (size > 8_000_000) { await reader.cancel(); throw new APIError(503, "Public API response exceeds its safe limit."); } chunks.push(value); }
      } finally { reader.releaseLock(); }
      const bytes = new Uint8Array(size); let offset = 0;
      for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.byteLength; }
      let data: unknown;
      try { data = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes)); }
      catch { throw new APIError(503, "Public API returned invalid data."); }
      if (!response.ok) {
        const message = data && typeof data === "object" && "error" in data && typeof data.error === "string" ? data.error : "Public API is temporarily unavailable.";
        throw new APIError(response.status, message);
      }
      return data as T;
    } finally {
      clearTimeout(timer);
      for (const source of sources) source.removeEventListener("abort", abort);
    }
  };
}

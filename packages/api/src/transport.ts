import { publicReadCacheTTLs } from "./cache-policy.ts";

export type RequestOptions = {
  signal?: AbortSignal;
  cache?: RequestCache;
  /** Retained for source compatibility; HTTP freshness owns caching. Next's
   * persistent stale-on-error cache is deliberately not enabled by this client. */
  next?: { revalidate?: number; tags?: string[] };
  deadlineMs?: number;
  /** Extra attempts for a transient failure of an idempotent GET (network
   * error, 429, 502, 503, 504), inside deadlineMs. Default 3; other methods never retry. */
  retries?: number;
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
    const deadline = input.deadlineMs ?? options.deadlineMs ?? 12_000;
    const started = Date.now();
    const timer = setTimeout(() => controller.abort(new DOMException("Public API request timed out.", "TimeoutError")), deadline);
    const signal = controller.signal;
    const retries = method === "GET" ? Math.max(0, input.retries ?? options.retries ?? 3) : 0;
    const anonymous = sharedRoute && !headers.has("cookie") && !headers.has("authorization") &&
      !url.searchParams.has("ownership") && body === undefined;
    const requestedCache = input.cache ?? options.cache;
    // Let shared HTTP caches obey the origin's hard expiry. Persistent Next
    // revalidation can serve stale on failure; force-cache can retain critical
    // wallet/config reads, so neither is forwarded through this boundary.
    const cache = anonymous ? (requestedCache === "no-store" || requestedCache === "reload" || requestedCache === "no-cache" ? requestedCache : "default") : "no-store";
    async function attempt(): Promise<{ data?: T; error?: unknown; transient: boolean; retryAfterMs?: number }> {
      let response: Response;
      try {
        response = await (options.fetcher ?? fetch)(url, {
          method, headers, body, signal, cache, ...(anonymous ? { credentials: "omit" } : {}),
        } as RequestInit);
      } catch (error) {
        // A network failure is transient; our own deadline or the caller's abort is not.
        return { error, transient: !signal.aborted };
      }
      input.onResponse?.(response);
      const transient = [429, 502, 503, 504].includes(response.status);
      // A missing or empty header is no hint (Number(null) would be 0 s).
      const header = response.headers.get("retry-after")?.trim();
      const retryAfter = header ? Number(header) : NaN;
      const retryAfterMs = Number.isFinite(retryAfter) && retryAfter >= 0 ? retryAfter * 1000 : undefined;
      try {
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
        return { data: data as T, transient: false };
      } catch (error) {
        return { error, transient: transient && !signal.aborted, retryAfterMs };
      }
    }
    try {
      // #373: a transient failure retries quietly with jittered backoff inside
      // the same deadline, so a short API stall never reaches the user.
      for (let failures = 0; ; failures++) {
        const result = await attempt();
        if (result.error === undefined) return result.data as T;
        const backoff = Math.min(result.retryAfterMs ?? 300 * 3 ** failures, 3_000) * (0.7 + Math.random() * 0.6);
        if (!result.transient || failures >= retries || Date.now() - started + backoff >= deadline) throw result.error;
        await new Promise<void>((resolve, reject) => {
          const wait = setTimeout(() => { signal.removeEventListener("abort", stop); resolve(); }, backoff);
          const stop = () => { clearTimeout(wait); reject(signal.reason); };
          signal.addEventListener("abort", stop, { once: true });
        });
      }
    } finally {
      clearTimeout(timer);
      for (const source of sources) source.removeEventListener("abort", abort);
    }
  };
}

import { isValidIpfsCid, validateIpfsPath } from "@aggro/types/ipfs";

export interface Env {
  MEDIA_DELIVERY_KEYS: string;
  IMAGES: ImagesBinding;
}
interface DeliveryPayload { v: 1; kid: string; exp: number; cid: string; path: string }
const PRESETS = { small: 384, large: 1024 } as const;
const ORIGIN = "https://gateway.pinata.cloud/ipfs/";
const MAX_INPUT_BYTES = 20 * 1024 * 1024;
const UPSTREAM_TIMEOUT_MS = 8_000;
const IMAGE_TYPES = new Set(["image/jpeg", "image/png", "image/gif", "image/webp", "image/avif"]);

function decodeBase64Url(value: string): Uint8Array<ArrayBuffer> {
  if (!value || !/^[A-Za-z0-9_-]+$/.test(value) || value.length % 4 === 1) throw new Error("Invalid encoding");
  const bytes = Uint8Array.from(atob(value.replace(/-/g, "+").replace(/_/g, "/")), c => c.charCodeAt(0));
  // Reject alternate encodings with nonzero unused padding bits.
  if (btoa(String.fromCharCode(...bytes)).replace(/=/g, "").replace(/\+/g, "-").replace(/\//g, "_") !== value) throw new Error("Noncanonical encoding");
  return bytes;
}

async function verifyToken(token: string, serializedKeys: string): Promise<DeliveryPayload | null> {
  try {
    if (token.length > 8192) return null;
    const parts = token.split(".");
    if (parts.length !== 2) return null;
    const bytes = decodeBase64Url(parts[0]);
    const payload: unknown = JSON.parse(new TextDecoder("utf-8", { fatal: true, ignoreBOM: false }).decode(bytes));
    if (!payload || typeof payload !== "object" || Array.isArray(payload)) return null;
    const p = payload as Record<string, unknown>;
    if (Object.keys(p).sort().join(",") !== "cid,exp,kid,path,v" || p.v !== 1 ||
      typeof p.kid !== "string" || !/^[A-Za-z0-9_-]{1,64}$/.test(p.kid) ||
      typeof p.exp !== "number" || !Number.isSafeInteger(p.exp) || p.exp <= Math.floor(Date.now() / 1000) ||
      typeof p.cid !== "string" || !isValidIpfsCid(p.cid) || typeof p.path !== "string" || !validateIpfsPath(p.path)) return null;
    const keys: unknown = JSON.parse(serializedKeys);
    if (!keys || typeof keys !== "object" || Array.isArray(keys) || !Object.hasOwn(keys, p.kid)) return null;
    const secret = (keys as Record<string, unknown>)[p.kid];
    if (typeof secret !== "string" || secret.length > 1024) return null;
    const keyBytes = decodeBase64Url(secret);
    if (keyBytes.byteLength < 32) return null;
    const signature = decodeBase64Url(parts[1]);
    if (signature.byteLength !== 32) return null;
    const key = await crypto.subtle.importKey("raw", keyBytes, { name: "HMAC", hash: "SHA-256" }, false, ["verify"]);
    return await crypto.subtle.verify("HMAC", key, signature, bytes) ? payload as DeliveryPayload : null;
  } catch { return null; }
}

function headers(): Headers {
  return new Headers({
    "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff",
    "Access-Control-Allow-Origin": "*", "Timing-Allow-Origin": "*", "Vary": "Accept",
    "Content-Security-Policy": "default-src 'none'; sandbox", "Referrer-Policy": "no-referrer",
  });
}
function failure(status: number, message: string): Response {
  return new Response(message, { status, headers: headers() });
}
function original(source: string): Response {
  const h = headers(); h.set("Location", source); h.set("X-Media-Delivery", "original");
  return new Response(null, { status: 307, headers: h });
}
function supportsWebP(accept: string): boolean {
  return accept.split(",").some(part => {
    const [type, ...params] = part.trim().toLowerCase().split(";");
    if (type !== "image/webp") return false;
    const q = params.map(p => p.trim()).find(p => p.startsWith("q="));
    return !q || Number(q.slice(2)) > 0;
  });
}
function limitInput(stream: ReadableStream<Uint8Array>, signal: AbortSignal): ReadableStream<Uint8Array> {
  let received = 0;
  return stream.pipeThrough(new TransformStream({
    transform(chunk, controller) {
      received += chunk.byteLength;
      if (signal.aborted || received > MAX_INPUT_BYTES) throw new Error("Image input limit exceeded");
      controller.enqueue(chunk);
    },
  }));
}
/** Keep the origin deadline alive until the transformed output stream finishes. */
function finishStream(stream: ReadableStream<Uint8Array>, controller: AbortController, timeout: ReturnType<typeof setTimeout>): ReadableStream<Uint8Array> {
  const reader = stream.getReader();
  let onAbort: () => void;
  const cleanup = () => { clearTimeout(timeout); controller.signal.removeEventListener("abort", onAbort); };
  return new ReadableStream({
    start(output) {
      onAbort = () => {
        cleanup();
        output.error(new Error("Image deadline exceeded"));
        void reader.cancel().catch(() => {});
      };
      controller.signal.addEventListener("abort", onAbort, { once: true });
      if (controller.signal.aborted) onAbort();
    },
    async pull(output) {
      try {
        const next = await reader.read();
        if (controller.signal.aborted) return;
        if (next.done) { cleanup(); output.close(); }
        else output.enqueue(next.value);
      } catch (error) { cleanup(); output.error(error); controller.abort(); }
    },
    async cancel(reason) { cleanup(); controller.abort(); await reader.cancel(reason); },
  });
}
function clientResponse(response: Response, exp: number, cacheStatus: "HIT" | "MISS"): Response {
  const h = headers();
  h.set("Content-Type", "image/webp");
  h.set("Cache-Control", `public, max-age=${Math.max(0, Math.min(3600, exp - Math.floor(Date.now() / 1000)))}`);
  h.set("X-Media-Delivery", "optimized");
  h.set("X-Media-Cache", cacheStatus);
  return new Response(response.body, { status: 200, headers: h });
}

export default {
  async fetch(request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
    const url = new URL(request.url);
    if (url.pathname !== "/v1/image") return failure(404, "Not found");
    if (request.method !== "GET") {
      const response = failure(405, "Method not allowed"); response.headers.set("Allow", "GET"); return response;
    }
    if ([...url.searchParams.keys()].some(k => k !== "token" && k !== "preset") ||
      url.searchParams.getAll("token").length !== 1 || url.searchParams.getAll("preset").length !== 1) return failure(400, "Invalid parameters");
    const preset = url.searchParams.get("preset")!;
    if (!Object.hasOwn(PRESETS, preset)) return failure(400, "Invalid preset");
    // Authorization is deliberately before cache access, including for an existing transformation.
    const payload = await verifyToken(url.searchParams.get("token")!, env.MEDIA_DELIVERY_KEYS);
    if (!payload) return failure(403, "Invalid or expired delivery token");
    const source = `${ORIGIN}${payload.cid}${payload.path}`;
    if (!supportsWebP(request.headers.get("Accept") ?? "")) return original(source);
    const cacheUrl = new URL("/cache/v1", url.origin);
    cacheUrl.search = new URLSearchParams({ cid: payload.cid, path: payload.path, preset, format: "webp" }).toString();
    const cacheKey = new Request(cacheUrl);
    // Cache is provider-managed transient edge storage; no bucket, pinning, or persistence binding.
    const cache = caches.default;
    try {
      const cached = await cache.match(cacheKey);
      if (cached) return clientResponse(cached, payload.exp, "HIT");
    } catch { /* Cache unavailability must not prevent a valid request. */ }
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), UPSTREAM_TIMEOUT_MS);
    let streaming = false;
    try {
      const upstream = await fetch(source, { redirect: "manual", signal: controller.signal, headers: { Accept: "image/*" } });
      // Never follow or return upstream Location; even same-origin directory redirects fail closed.
      if (upstream.status >= 300 && upstream.status < 400) {
        await upstream.body?.cancel(); return failure(502, "Image origin redirect rejected");
      }
      if (!upstream.ok) {
        await upstream.body?.cancel();
        return failure(upstream.status === 404 ? 404 : 502, "Image origin unavailable");
      }
      const type = upstream.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
      const contentLength = upstream.headers.get("Content-Length");
      if (!upstream.body || !type || !IMAGE_TYPES.has(type) ||
        (contentLength !== null && (!/^\d+$/.test(contentLength) || Number(contentLength) > MAX_INPUT_BYTES))) {
        await upstream.body?.cancel(); return original(source);
      }
      const transformation = env.IMAGES.input(limitInput(upstream.body, controller.signal))
        .transform({ width: PRESETS[preset as keyof typeof PRESETS], fit: "scale-down" })
        .output({ format: "image/webp", quality: 75, anim: true });
      // The deadline includes stream ingestion and transformation, not just origin headers.
      const deadline = new Promise<never>((_resolve, reject) => {
        if (controller.signal.aborted) reject(new Error("Image deadline exceeded"));
        else controller.signal.addEventListener("abort", () => reject(new Error("Image deadline exceeded")), { once: true });
      });
      const result = await Promise.race([transformation, deadline]);
      const transformed = result.response();
      if (!transformed.ok || transformed.headers.get("Content-Type")?.split(";")[0] !== "image/webp") {
        await transformed.body?.cancel(); return original(source);
      }
      // Provider cache survives descriptor renewal. Browser caching cannot extend descriptor expiry.
      if (!transformed.body) return original(source);
      const body = finishStream(transformed.body, controller, timeout);
      streaming = true;
      const cacheResponse = new Response(body, {
        headers: { "Content-Type": "image/webp", "Cache-Control": "public, max-age=31536000, immutable" },
      });
      ctx.waitUntil(cache.put(cacheKey, cacheResponse.clone()).catch(() => {}));
      return clientResponse(cacheResponse, payload.exp, "MISS");
    } catch {
      // Includes free-plan quota code 9422, unsupported animation/format, byte cap, and deadline.
      return original(source);
    } finally {
      if (!streaming) { clearTimeout(timeout); controller.abort(); }
    }
  },
};

import { createHmac } from "node:crypto";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import worker, { type Env } from "./index";

const CID = "QmYwAPJzv5CZsnAzt8auVZRnGiRAzyehMV1xGCQdhVPJRV";
const SECRET = Buffer.alloc(32, 7);
const exp = () => Math.floor(Date.now() / 1000) + 3600;
function token(overrides: Record<string, unknown> = {}, secret = SECRET): string {
  const payload = Buffer.from(JSON.stringify({ v: 1, kid: "current", exp: exp(), cid: CID, path: "/art.png", ...overrides }));
  return payload.toString("base64url") + "." + createHmac("sha256", secret).update(payload).digest("base64url");
}
function request(signed = token(), preset = "small", accept = "image/avif,image/webp,*/*", extra: RequestInit = {}): Request {
  return new Request(`https://media.example/v1/image?token=${signed}&preset=${preset}`, { headers: { Accept: accept }, ...extra });
}
const pending: Promise<unknown>[] = [];
const ctx = { waitUntil: (promise: Promise<unknown>) => pending.push(promise) } as unknown as ExecutionContext;
let env: Env;
let store: Map<string, Response>;
let match: ReturnType<typeof vi.fn>;
let put: ReturnType<typeof vi.fn>;
let transform: ReturnType<typeof vi.fn>;
let output: ReturnType<typeof vi.fn>;
let input: ReturnType<typeof vi.fn>;
let upstream: ReturnType<typeof vi.fn>;

beforeEach(() => {
  store = new Map(); pending.length = 0;
  match = vi.fn(async (r: Request) => store.get(r.url)?.clone());
  put = vi.fn(async (r: Request, response: Response) => { store.set(r.url, response); });
  vi.stubGlobal("caches", { default: { match, put } });
  output = vi.fn(async () => ({ response: () => new Response("optimized", { headers: { "Content-Type": "image/webp", "Set-Cookie": "bad=1" } }) }));
  transform = vi.fn(() => ({ output }));
  input = vi.fn(() => ({ transform }));
  env = { MEDIA_DELIVERY_KEYS: JSON.stringify({ current: SECRET.toString("base64url") }), IMAGES: { input } as unknown as ImagesBinding };
  upstream = vi.fn(async () => new Response("original", { headers: { "Content-Type": "image/png" } }));
  vi.stubGlobal("fetch", upstream);
});
afterEach(async () => { await Promise.all(pending); vi.useRealTimers(); vi.unstubAllGlobals(); });

describe("signed image delivery", () => {
  it("transforms a validated CID/path with fixed origin, two fixed sizes, WebP and animation", async () => {
    const response = await worker.fetch(request(), env, ctx);
    expect(response.status).toBe(200);
    expect(response.headers.get("X-Media-Cache")).toBe("MISS");
    expect(await response.text()).toBe("optimized");
    expect(upstream).toHaveBeenCalledWith(`https://gateway.pinata.cloud/ipfs/${CID}/art.png`, expect.objectContaining({ redirect: "manual", headers: { Accept: "image/*" } }));
    expect(transform).toHaveBeenCalledWith({ width: 384, fit: "scale-down" });
    expect(output).toHaveBeenCalledWith({ format: "image/webp", quality: 75, anim: true });
    expect(response.headers.get("Vary")).toBe("Accept");
    expect(response.headers.has("Set-Cookie")).toBe(false);
    expect(response.headers.get("Content-Security-Policy")).toContain("sandbox");
    await worker.fetch(request(token(), "large"), env, ctx);
    expect(transform).toHaveBeenLastCalledWith({ width: 1024, fit: "scale-down" });
  });
  it("verifies the fixed Go API signer fixture across the language boundary", async () => {
    env.MEDIA_DELIVERY_KEYS = JSON.stringify({ "test-1": Buffer.from("k".repeat(32)).toString("base64url") });
    const fixture = "eyJ2IjoxLCJraWQiOiJ0ZXN0LTEiLCJleHAiOjE3OTQ3MDA4MDAsImNpZCI6IlFtU1JGTlR4SGl6cmNvWHVOYjJvS2JrU2dLcHQ2bnBYdzhQTjdXRWg2aExTYlEiLCJwYXRoIjoiL2FydC5wbmcifQ.y-xyi6tQhfVN4GDHgVL3HmaV90F5f3CR9bU5bCb0CGU";
    const response = await worker.fetch(request(fixture), env, ctx);
    expect(response.status).toBe(200);
    expect(await response.text()).toBe("optimized");
    expect(upstream).toHaveBeenCalledWith("https://gateway.pinata.cloud/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ/art.png", expect.anything());
  });
  it("keeps output streaming after headers and cancels a stalled stream at the deadline", async () => {
    vi.useFakeTimers();
    output.mockResolvedValueOnce({ response: () => new Response(new ReadableStream({ start(c) { c.enqueue(new TextEncoder().encode("first")); } }), { headers: { "Content-Type": "image/webp" } }) });
    const running = worker.fetch(request(), env, ctx);
    await vi.waitFor(() => expect(output).toHaveBeenCalled());
    const response = await running;
    const reader = response.body!.getReader();
    expect(new TextDecoder().decode((await reader.read()).value)).toBe("first");
    const stalled = reader.read();
    const rejection = expect(stalled).rejects.toThrow("Image deadline exceeded");
    await vi.advanceTimersByTimeAsync(8000);
    await rejection;
  });
  it("never forwards incoming credentials, authorization, range, or resize parameters", async () => {
    await worker.fetch(request(token(), "small", "image/webp", { headers: { Accept: "image/webp", Cookie: "secret", Authorization: "Bearer secret", Range: "bytes=0-9" } }), env, ctx);
    expect(upstream.mock.calls[0][1].headers).toEqual({ Accept: "image/*" });
    const invalid = new Request(request().url + "&width=8000");
    expect((await worker.fetch(invalid, env, ctx)).status).toBe(400);
  });
  it("shares edge variants across renewed signatures and revalidates authorization before a cache hit", async () => {
    await worker.fetch(request(), env, ctx); await Promise.all(pending);
    const next = token({ exp: exp() + 100 });
    const cached = await worker.fetch(request(next), env, ctx);
    expect(cached.status).toBe(200);
    expect(cached.headers.get("X-Media-Cache")).toBe("HIT");
    expect(upstream).toHaveBeenCalledTimes(1);
    expect(store.size).toBe(1);
    expect([...store.keys()][0]).not.toContain("token");
    expect([...store.keys()][0]).toContain("format=webp");
    match.mockClear();
    expect((await worker.fetch(request(token({ exp: 1 })), env, ctx)).status).toBe(403);
    expect(match).not.toHaveBeenCalled();
    expect((await worker.fetch(request(token({}, Buffer.alloc(32, 8))), env, ctx)).status).toBe(403);
    expect(match).not.toHaveBeenCalled();
  });
  it.each([
    { v: 2 }, { kid: "unknown" }, { exp: 1 }, { exp: 1.5 }, { cid: "not-a-cid" }, { path: "/../secret" },
    { path: "/%2e%2e/secret" }, { path: "/x%2fy" }, { path: "/%252fsecret" }, { path: "/a?url=https://evil.example" },
    { path: "/x#fragment" }, { path: "/a\\b" }, { path: "/a%00b" }, { path: "/a%" }, { extra: "unexpected" },
  ])("rejects signed invalid payload %j without touching cache or network", async overrides => {
    expect((await worker.fetch(request(token(overrides)), env, ctx)).status).toBe(403);
    expect(match).not.toHaveBeenCalled(); expect(upstream).not.toHaveBeenCalled();
  });
  it.each(["", ".", "bad.token", "abc.def.extra", "a".repeat(9000)])("rejects malformed token", async signed => {
    expect((await worker.fetch(request(signed), env, ctx)).status).toBe(403);
    expect(upstream).not.toHaveBeenCalled();
  });
  it("rejects modified valid payload and supports overlap for key rotation", async () => {
    const parts = token().split(".");
    const modified = Buffer.from(JSON.stringify({ v: 1, kid: "current", exp: exp(), cid: CID, path: "/other" })).toString("base64url");
    expect((await worker.fetch(request(modified + "." + parts[1]), env, ctx)).status).toBe(403);
    env.MEDIA_DELIVERY_KEYS = JSON.stringify({ current: SECRET.toString("base64url"), next: SECRET.toString("base64url") });
    expect((await worker.fetch(request(token({ kid: "next" })), env, ctx)).status).toBe(200);
  });
  it.each(["small&preset=large", "huge"])("rejects duplicate or invalid presets", async preset => {
    expect((await worker.fetch(request(token(), preset), env, ctx)).status).toBe(400);
    expect(upstream).not.toHaveBeenCalled();
  });
  it("rejects duplicate tokens and non-GET methods", async () => {
    expect((await worker.fetch(new Request(request().url + "&token=x"), env, ctx)).status).toBe(400);
    expect((await worker.fetch(request(token(), "small", "image/webp", { method: "POST" }), env, ctx)).status).toBe(405);
    expect((await worker.fetch(new Request("https://media.example/cache/v1"), env, ctx)).status).toBe(404);
  });
  it.each(["image/avif", "image/*", "image/webp;q=0,image/avif", ""])("redirects older/non-WebP clients without another format variant: %s", async accept => {
    const response = await worker.fetch(request(token(), "small", accept), env, ctx);
    expect(response.status).toBe(307); expect(response.headers.get("Cache-Control")).toBe("no-store");
    expect(response.headers.get("Location")).toBe(`https://gateway.pinata.cloud/ipfs/${CID}/art.png`);
    expect(upstream).not.toHaveBeenCalled(); expect(match).not.toHaveBeenCalled();
  });
  it("accepts explicitly supported WebP with a positive quality", async () => {
    expect((await worker.fetch(request(token(), "small", "image/webp;q=0.5"), env, ctx)).status).toBe(200);
  });
  it.each([9422, 9412, 9406])("falls back to the fixed original on transform error %s without caching", async code => {
    output.mockRejectedValueOnce(Object.assign(new Error("transform failed"), { code }));
    const response = await worker.fetch(request(), env, ctx);
    expect(response.status).toBe(307); expect(response.headers.get("Cache-Control")).toBe("no-store");
    expect(put).not.toHaveBeenCalled();
  });
  it.each(["https://evil.example/payload", `/ipfs/${CID}/art.png/`, "http://169.254.169.254/latest/meta-data"])("blocks gateway redirect %s without forwarding Location", async location => {
    upstream.mockResolvedValueOnce(new Response(null, { status: 302, headers: { Location: location } }));
    const response = await worker.fetch(request(), env, ctx);
    expect(response.status).toBe(502); expect(response.headers.has("Location")).toBe(false);
    expect(upstream).toHaveBeenCalledTimes(1); expect(input).not.toHaveBeenCalled();
  });
  it.each(["text/html", "image/svg+xml", "application/octet-stream"])("never transforms unsupported content type %s", async type => {
    upstream.mockResolvedValueOnce(new Response("bad", { headers: { "Content-Type": type } }));
    expect((await worker.fetch(request(), env, ctx)).status).toBe(307); expect(input).not.toHaveBeenCalled();
  });
  it("bounds declared source size before feeding the Images binding", async () => {
    upstream.mockResolvedValueOnce(new Response("original", { headers: { "Content-Type": "image/png", "Content-Length": String(20 * 1024 * 1024 + 1) } }));
    expect((await worker.fetch(request(), env, ctx)).status).toBe(307); expect(input).not.toHaveBeenCalled();
  });
  it("enforces the input byte cap even without Content-Length", async () => {
    upstream.mockResolvedValueOnce(new Response(new ReadableStream({ start(c) { c.enqueue(new Uint8Array(20 * 1024 * 1024)); c.enqueue(new Uint8Array(1)); c.close(); } }), { headers: { "Content-Type": "image/png" } }));
    input.mockImplementationOnce((stream: ReadableStream) => ({ transform: () => ({ output: async () => {
      await new Response(stream).arrayBuffer(); return { response: () => new Response("should not happen", { headers: { "Content-Type": "image/webp" } }) };
    } }) }));
    expect((await worker.fetch(request(), env, ctx)).status).toBe(307); expect(put).not.toHaveBeenCalled();
  });
  it("aborts stalled origin requests after eight seconds", async () => {
    vi.useFakeTimers();
    upstream.mockImplementationOnce((_url: string, init: RequestInit) => new Promise((_resolve, reject) => {
      init.signal!.addEventListener("abort", () => reject(new Error("aborted")));
    }));
    const running = worker.fetch(request(), env, ctx);
    // WebCrypto uses real async work even while timers are faked.
    await vi.waitFor(() => expect(upstream).toHaveBeenCalled());
    await vi.advanceTimersByTimeAsync(8000);
    expect((await running).status).toBe(307); expect(put).not.toHaveBeenCalled();
  });
  it("bounds stalled image processing after origin headers arrive", async () => {
    vi.useFakeTimers();
    output.mockImplementationOnce(() => new Promise(() => {}));
    const running = worker.fetch(request(), env, ctx);
    await vi.waitFor(() => expect(output).toHaveBeenCalled());
    await vi.advanceTimersByTimeAsync(8000);
    expect((await running).status).toBe(307);
    expect(put).not.toHaveBeenCalled();
  });
  it.each([404, 429, 500])("does not cache upstream failures: %s", async status => {
    upstream.mockResolvedValueOnce(new Response("failed", { status }));
    expect((await worker.fetch(request(), env, ctx)).status).toBe(status === 404 ? 404 : 502);
    expect(input).not.toHaveBeenCalled(); expect(put).not.toHaveBeenCalled();
  });
  it("continues when edge cache is unavailable", async () => {
    match.mockRejectedValueOnce(new Error("cache read")); put.mockRejectedValueOnce(new Error("cache write"));
    expect((await worker.fetch(request(), env, ctx)).status).toBe(200);
    await Promise.all(pending);
  });
  it("rejects missing/malformed/weak key configuration safely", async () => {
    for (const config of ["", "[]", "{", JSON.stringify({ current: "abc" }), JSON.stringify({ current: Buffer.alloc(16).toString("base64url") })]) {
      env.MEDIA_DELIVERY_KEYS = config;
      expect((await worker.fetch(request(), env, ctx)).status).toBe(403);
    }
    expect(upstream).not.toHaveBeenCalled();
  });
});

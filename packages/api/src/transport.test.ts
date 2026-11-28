// @vitest-environment node
import { afterEach, describe, expect, it, vi } from "vitest";
import { createAPIClient, APIError } from "./index.ts";

afterEach(() => vi.restoreAllMocks());

function json(value: unknown, status = 200) {
  return new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });
}

describe("public API transport", () => {
  it.each([
    "http://provider.example", "ftp://api.example", "https://user:password@api.example",
    "https://api.example/private", "https://api.example/?token=secret", "https://api.example/#token",
  ])("rejects an unsafe API origin: %s", (origin) => {
    expect(() => createAPIClient(origin)).toThrow(/HTTPS origin/);
  });

  it.each(["https://api.example", "http://localhost:8080", "http://127.0.0.1:8080", "http://[::1]:8080"])("accepts a supported API origin: %s", async (origin) => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json({ listings: [] }));
    await createAPIClient(origin, { fetcher }).home();
    expect(new URL(String(fetcher.mock.calls[0][0])).origin).toBe(origin);
  });

  it("encodes route and query values without changing the trusted origin", async () => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => json({}));
    const client = createAPIClient("https://api.example", { fetcher });
    await client.collectionDesk({ path: { chain: "cardano", policy: "policy/with?query#fragment" }, query: { limit: 50, offset: 100 } });
    const url = new URL(String(fetcher.mock.calls[0][0]));
    expect(url.origin).toBe("https://api.example");
    expect(url.pathname).toBe("/collections/cardano/policy%2Fwith%3Fquery%23fragment/desk");
    expect(url.searchParams.get("limit")).toBe("50");
    expect(url.searchParams.get("offset")).toBe("100");
    expect(url.hash).toBe("");
    await client.search({ query: { q: "name & extra=evil + space" } });
    const search = new URL(String(fetcher.mock.calls[1][0]));
    expect([...search.searchParams]).toEqual([["q", "name & extra=evil + space"]]);
  });

  it("uses the anonymous HTTP policy without a persistent framework cache", async () => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => json([]));
    await createAPIClient("https://api.example", { fetcher }).listings();
    expect(fetcher.mock.calls[0][1]).toMatchObject({ cache: "default", credentials: "omit" });
    await createAPIClient("https://api.example", { fetcher, next: { revalidate: 30 }, cache: "force-cache" }).collections();
    expect(fetcher.mock.calls[1][1]).toMatchObject({ cache: "default", credentials: "omit" });
    expect(fetcher.mock.calls[1][1]).not.toHaveProperty("next");
    await createAPIClient("https://api.example", { fetcher }).listings({ cache: "no-store" });
    expect(fetcher.mock.calls[2][1]).toMatchObject({ cache: "no-store" });
  });

  it("forces config, ownership, wallet and transaction reads fresh even with cache overrides", async () => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => json({}));
    const client = createAPIClient("https://api.example", { fetcher, next: { revalidate: 60 }, cache: "force-cache" });
    await client.publicConfig();
    await client.holdings({ path: { chain: "cardano" } });
    await client.collection({ path: { chain: "cardano", policy: "a".repeat(56) }, query: { ownership: "live" } });
    await client.protocol();
    for (const [, request] of fetcher.mock.calls) {
      expect(request?.cache).toBe("no-store");
      expect(request).not.toHaveProperty("next");
    }
  });

  it("never shares cookie or Authorization representations of allowlisted paths", async () => {
    const { createTransport } = await import("./transport.ts");
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => json({}));
    const request = createTransport("https://api.example", { fetcher, next: { revalidate: 30 }, cache: "force-cache" });
    await request("GET", "/home", { headers: { Cookie: "session=private" } });
    await request("GET", "/home", { headers: { Authorization: "Bearer private" } });
    for (const [, input] of fetcher.mock.calls) {
      expect(input?.cache).toBe("no-store");
      expect(input).not.toHaveProperty("next");
      expect(input).not.toHaveProperty("credentials");
    }
  });

  it("keeps large integer strings intact in request and response JSON", async () => {
    const amount = "900719925474099312345";
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json({ amountLovelace: amount }));
    const client = createAPIClient("https://api.example", { fetcher });
    const reply = await client.utxos({ body: { address: "addr_test1sample" } });
    expect(reply).toEqual({ amountLovelace: amount });
    expect(fetcher.mock.calls[0][1]?.body).toBe('{"address":"addr_test1sample"}');
    expect(new Headers(fetcher.mock.calls[0][1]?.headers).get("content-type")).toBe("application/json");
  });

  it("sends signed multipart uploads without overriding their boundary", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json({ id: "image-id", url: "https://api.example/media/image-id" }));
    const data = new FormData();
    data.append("file", new Blob(["image bytes"], { type: "image/png" }), "logo.png");
    await createAPIClient("https://api.example", { fetcher }).uploadMedia({ body: data, headers: {
      "X-Upload-Chain": "cardano", "X-Upload-Policy": "a".repeat(56), "X-Upload-Kind": "logo",
      "X-Upload-Hash": "b".repeat(64), "X-Upload-Timestamp": "1234", "X-Upload-Signature": "signature", "X-Upload-Key": "key",
    } });
    const request = fetcher.mock.calls[0][1];
    expect(request?.body).toBe(data);
    const headers = new Headers(request?.headers);
    expect(headers.has("content-type")).toBe(false);
    expect(headers.get("x-upload-signature")).toBe("signature");
    expect(headers.get("x-upload-hash")).toBe("b".repeat(64));
  });

  it("retains HTTP rejection status and handles malformed or empty responses", async () => {
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(json({ error: "Too many requests." }, 429))
      .mockResolvedValueOnce(new Response("<html>Bad gateway</html>", { status: 502 }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    const client = createAPIClient("https://api.example", { fetcher, retries: 0 });
    await expect(client.home()).rejects.toMatchObject({ name: "APIError", status: 429, message: "Too many requests." });
    await expect(client.home()).rejects.toMatchObject({ name: "APIError", status: 503, message: "Public API returned invalid data." });
    await expect(client.home()).rejects.toThrow("Public API returned an empty response.");
  });

  it("cancels an oversized response before accepting partial JSON", async () => {
    const cancel = vi.fn();
    const stream = new ReadableStream<Uint8Array>({
      start(controller) { controller.enqueue(new Uint8Array(8_000_001)); },
      cancel,
    });
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(stream));
    await expect(createAPIClient("https://api.example", { fetcher }).home()).rejects.toEqual(new APIError(503, "Public API response exceeds its safe limit."));
    expect(cancel).toHaveBeenCalledOnce();
  });

  it("honors user cancellation and an independent request deadline", async () => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async (_url, init) => {
      const signal = init?.signal;
      if (!signal) throw new Error("Request lacks an abort signal.");
      return new Promise<Response>((_resolve, reject) => {
        if (signal.aborted) reject(signal.reason);
        else signal.addEventListener("abort", () => reject(signal.reason), { once: true });
      });
    });
    const client = createAPIClient("https://api.example", { fetcher });
    const controller = new AbortController();
    controller.abort(new DOMException("Navigation canceled", "AbortError"));
    await expect(client.home({ signal: controller.signal })).rejects.toMatchObject({ name: "AbortError" });
    await expect(client.home({ deadlineMs: 5 })).rejects.toMatchObject({ name: "TimeoutError" });
  });

  it("supports webviews without AbortSignal.any or timeout and cleans up listeners", async () => {
    const controller = new AbortController();
    const remove = vi.spyOn(controller.signal, "removeEventListener");
    vi.spyOn(AbortSignal, "any").mockImplementation(() => { throw new Error("unsupported"); });
    vi.spyOn(AbortSignal, "timeout").mockImplementation(() => { throw new Error("unsupported"); });
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json([]));
    await expect(createAPIClient("https://api.example", { fetcher, signal: controller.signal }).collections()).resolves.toEqual([]);
    expect(remove).toHaveBeenCalledWith("abort", expect.any(Function));
    const failed = vi.fn<typeof fetch>().mockRejectedValue(new Error("offline"));
    await expect(createAPIClient("https://api.example", { fetcher: failed, signal: controller.signal }).home()).rejects.toThrow("offline");
    expect(remove).toHaveBeenCalledTimes(2);
  });

  // #373: a transient failure never reaches the user when a quick retry works.
  it("retries a transient GET failure quietly and returns the recovered response", async () => {
    const fetcher = vi.fn<typeof fetch>()
      .mockRejectedValueOnce(new TypeError("fetch failed"))
      .mockResolvedValueOnce(new Response("<html>Bad gateway</html>", { status: 502 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: "Public reads are busy; retry shortly." }), { status: 503, headers: { "retry-after": "0" } }))
      .mockResolvedValueOnce(json({ listings: ["recovered"] }));
    await expect(createAPIClient("https://api.example", { fetcher }).home()).resolves.toEqual({ listings: ["recovered"] });
    expect(fetcher).toHaveBeenCalledTimes(4);
    // A 502 without Retry-After (Render's proxy) still backs off.
    const timed = vi.fn<typeof fetch>().mockResolvedValueOnce(new Response("bad gateway", { status: 502 })).mockResolvedValueOnce(json({}));
    const started = Date.now();
    await createAPIClient("https://api.example", { fetcher: timed }).home();
    expect(Date.now() - started).toBeGreaterThanOrEqual(200);
  });

  it("never retries a permanent failure, a write or past its deadline", async () => {
    const notFound = vi.fn<typeof fetch>().mockResolvedValue(json({ error: "Unknown asset." }, 404));
    await expect(createAPIClient("https://api.example", { fetcher: notFound }).home()).rejects.toMatchObject({ status: 404 });
    expect(notFound).toHaveBeenCalledOnce();
    const busy = vi.fn<typeof fetch>().mockImplementation(async () => json({ error: "busy" }, 503));
    await expect(createAPIClient("https://api.example", { fetcher: busy }).utxos({ body: { address: "addr_test1sample" } })).rejects.toMatchObject({ status: 503 });
    expect(busy).toHaveBeenCalledOnce();
    const slow = vi.fn<typeof fetch>().mockImplementation(async () => new Response(JSON.stringify({ error: "busy" }), { status: 503, headers: { "retry-after": "60" } }));
    const started = Date.now();
    await expect(createAPIClient("https://api.example", { fetcher: slow }).home({ deadlineMs: 500 })).rejects.toMatchObject({ status: 503 });
    expect(Date.now() - started).toBeLessThan(500);
    const exhausted = vi.fn<typeof fetch>().mockImplementation(async () => new Response(JSON.stringify({ error: "busy" }), { status: 503, headers: { "retry-after": "0" } }));
    await expect(createAPIClient("https://api.example", { fetcher: exhausted, retries: 2 }).home()).rejects.toMatchObject({ status: 503 });
    expect(exhausted).toHaveBeenCalledTimes(3);
  });
});

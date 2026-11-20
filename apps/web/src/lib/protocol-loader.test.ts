// @vitest-environment node
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const io = vi.hoisted(() => ({ connection: vi.fn(), fetcher: vi.fn<typeof fetch>() }));
vi.mock("next/server", () => ({ connection: io.connection }));
vi.mock("server-only", () => ({}));
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });

let loader: typeof import("./protocol-loader");
beforeEach(async () => {
  vi.resetModules();
  vi.resetAllMocks();
  vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.qa.example");
  vi.stubGlobal("fetch", io.fetcher);
  io.connection.mockResolvedValue(undefined);
  loader = await import("./protocol-loader");
});
afterEach(() => { vi.unstubAllGlobals(); vi.unstubAllEnvs(); });

it("reads /protocol and /config together after a request is available", async () => {
  io.fetcher.mockImplementation(async input => json(String(input).endsWith("/protocol") ? { generatedAt: "t", chains: [] } : { release: null }));
  const data = await loader.loadProtocolPage();
  expect(data?.overview.chains).toEqual([]);
  expect(data?.config.release).toBeNull();
  expect(io.connection).toHaveBeenCalled();
  expect(io.fetcher.mock.calls.map(([input]) => new URL(String(input)).pathname).sort()).toEqual(["/config", "/protocol"]);
});
it("returns null when either read fails", async () => {
  io.fetcher.mockImplementation(async input => String(input).endsWith("/config") ? json({ error: "down" }, 503) : json({ generatedAt: "t", chains: [] }));
  expect(await loader.loadProtocolPage()).toBeNull();
});

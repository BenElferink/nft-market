import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { queryClient, request } from "./api";

function json(value: unknown, status = 200) {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}
beforeEach(() => queryClient.clear());
afterEach(() => { cleanup(); queryClient.clear(); vi.unstubAllGlobals(); });
describe("SQL runtime session isolation", () => {
  it.each(["logout", "401", "expiry"])("discards an outstanding SQL read after %s", async (boundary) => {
    let finish!: (response: Response) => void;
    const deferred = new Promise<Response>((resolve) => { finish = resolve; });
    let authenticated = true;
    const fetcher = vi.fn(async (input: string | URL | Request, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/v1/runtime") return deferred;
      if (url === "/api/v1/forced-401") return json({}, 401);
      if (url === "/api/v1/session") {
        if (init?.method === "DELETE") { authenticated = false; return new Response(null, { status: 204 }); }
        return authenticated ? json({ authenticated: true, expiresAt: new Date(Date.now() + 60000).toISOString() }) : json({}, 401);
      }
      return json({ source: "fixture", status: "ok", data: {} });
    });
    vi.stubGlobal("fetch", fetcher);
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/infrastructure"]}><App /></MemoryRouter></QueryClientProvider>);
    await screen.findByRole("button", { name: "Sign out" });
    await waitFor(() => expect(fetcher.mock.calls.some(([url]) => url === "/api/v1/runtime")).toBe(true), { timeout: 5000 });
    expect(screen.queryByRole("button", { name: /Collect platform/ })).not.toBeInTheDocument();
    if (boundary === "logout") fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
    else if (boundary === "401") await act(async () => { await request("/api/v1/forced-401").catch(() => {}); });
    else act(() => queryClient.setQueryData(["session"], { authenticated: true, expiresAt: new Date(Date.now() + 40).toISOString() }));
    await screen.findByLabelText("Owner password");
    await act(async () => { finish(json({ schemaVersion: 1, platform: "render", readOnly: true, sources: { workers: { source: "private-late-read", status: "unavailable", data: null } } })); await deferred; });
    expect(queryClient.getQueryData(["runtime"])).toBeUndefined();
    expect(screen.queryByText("private-late-read")).not.toBeInTheDocument();
    expect(fetcher.mock.calls.some(([url]) => String(url).includes("refresh="))).toBe(false);
  });
});

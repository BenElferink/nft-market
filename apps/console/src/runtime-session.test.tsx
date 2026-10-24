import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { onlineManager, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, useNavigate } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { queryClient, request } from "./api";

function json(value: unknown, status = 200) {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}
function runtime(source: string) {
  return { schemaVersion: 1, platform: "cloud-run", readOnly: true, sources: { cloudRun: { source, status: "ok", sampledAt: "2026-10-24T10:00:00Z", checkedAt: "2026-10-24T10:00:00Z", reason: "", data: { resources: [] } } } };
}
function NavigateAway() {
  const navigate = useNavigate();
  return <><button onClick={() => navigate("/review-no-section")}>Leave runtime screen</button><button onClick={() => navigate("/sources")}>Open another screen</button></>;
}
beforeEach(() => queryClient.clear());
afterEach(() => { cleanup(); queryClient.clear(); onlineManager.setOnline(true); vi.unstubAllGlobals(); });
describe("native collection session isolation", () => {
  it.each(["logout", "401", "expiry", "unmount", "navigation", "another-screen", "next-session", "authenticated"])("keeps platform responses within the initiating lifecycle: %s", async (boundary) => {
    let finish!: (response: Response) => void;
    const deferred = new Promise<Response>((resolve) => { finish = resolve; });
    let authenticated = true;
    let session = 1;
    let collectionSignal: AbortSignal | null | undefined;
    const fetcher = vi.fn(async (input: string | URL | Request, init?: RequestInit) => {
      const url = String(input);
      if (url.includes("refresh=platform")) { collectionSignal = init?.signal; return deferred; }
      if (url === "/api/v1/forced-401") return json({}, 401);
      if (url === "/api/v1/session") {
        if (init?.method === "DELETE") { authenticated = false; return new Response(null, { status: 204 }); }
        if (init?.method === "POST") { authenticated = true; session++; }
        return authenticated ? json({ authenticated: true, expiresAt: new Date(Date.now() + 60000).toISOString() }) : json({}, 401);
      }
      if (url === "/api/v1/runtime") return json(runtime(`session-${session}-initial`));
      return json({ source: "fixture", status: "ok", sampledAt: new Date().toISOString(), intervalSeconds: 15, data: {} });
    });
    vi.stubGlobal("fetch", fetcher);
    const view = render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/infrastructure"]}><NavigateAway /><App /></MemoryRouter></QueryClientProvider>);
    fireEvent.click(await screen.findByRole("button", { name: "Collect platform evidence" }, { timeout: 5000 }));
    await waitFor(() => expect(fetcher.mock.calls.some(([url]) => String(url).includes("refresh=platform"))).toBe(true));
    if (boundary === "logout" || boundary === "next-session") {
      fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
      await screen.findByLabelText("Owner password");
    } else if (boundary === "401") {
      await act(async () => { await request("/api/v1/forced-401").catch(() => {}); });
      await screen.findByLabelText("Owner password");
    } else if (boundary === "expiry") {
      act(() => queryClient.setQueryData(["session"], { authenticated: true, expiresAt: new Date(Date.now() + 40).toISOString() }));
      await screen.findByLabelText("Owner password");
    } else if (boundary === "unmount") view.unmount();
    else if (boundary === "navigation") {
      fireEvent.click(screen.getByRole("button", { name: "Leave runtime screen" }));
      await screen.findByRole("heading", { name: "Page not found" });
    }
    if (boundary === "another-screen") {
      fireEvent.click(screen.getByRole("button", { name: "Open another screen" }));
      await screen.findByRole("heading", { name: "Sources & coverage" });
    }
    if (boundary === "next-session") {
      fireEvent.change(screen.getByLabelText("Owner password"), { target: { value: "synthetic-owner-password" } });
      fireEvent.click(screen.getByRole("button", { name: "Enter control room" }));
      await screen.findByRole("button", { name: "Collect platform evidence" });
      await waitFor(() => expect(queryClient.getQueryData(["runtime"])).toEqual(runtime("session-2-initial")));
    }
    const before = queryClient.getQueryData(["runtime"]);
    const late = runtime("private-session-1-late-platform-result");
    await act(async () => { finish(json(late)); await deferred; await Promise.resolve(); await Promise.resolve(); });
    expect(collectionSignal).toBeInstanceOf(AbortSignal);
    expect(collectionSignal?.aborted).toBe(boundary !== "authenticated");
    if (boundary === "authenticated") {
      expect(queryClient.getQueryData(["runtime"])).toEqual(late);
      expect(await screen.findByText("private-session-1-late-platform-result")).toBeInTheDocument();
    }
    else {
      expect(queryClient.getQueryData(["runtime"])).toBe(before);
      expect(screen.queryByText("private-session-1-late-platform-result")).not.toBeInTheDocument();
    }
  });
});

it("does not dispatch or publish an obsolete offline collection after screen navigation", async () => {
  queryClient.clear(); onlineManager.setOnline(true);
  let finish!: (response: Response) => void;
  let started!: () => void;
  const deferred = new Promise<Response>((resolve) => { finish = resolve; });
  const nativeStarted = new Promise<void>((resolve) => { started = resolve; });
  let nativeCalls = 0;
  vi.stubGlobal("fetch", vi.fn(async (input: string | URL | Request) => {
    const url = String(input);
    if (url.includes("refresh=platform")) { nativeCalls++; started(); return deferred; }
    if (url === "/api/v1/session") return json({ authenticated: true, expiresAt: new Date(Date.now() + 60000).toISOString() });
    if (url === "/api/v1/runtime") return json(runtime("initial-session-runtime"));
    return json({ source: "fixture", status: "ok", sampledAt: new Date().toISOString(), intervalSeconds: 15, data: {} });
  }));
  render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/infrastructure"]}><NavigateAway /><App /></MemoryRouter></QueryClientProvider>);
  const collect = await screen.findByRole("button", { name: "Collect platform evidence" }, { timeout: 5000 });
  act(() => onlineManager.setOnline(false));
  fireEvent.click(collect);
  await waitFor(() => expect(queryClient.getMutationCache().getAll().some((mutation) => mutation.state.isPaused)).toBe(true));
  expect(nativeCalls).toBe(0);
  fireEvent.click(screen.getByRole("button", { name: "Open another screen" }));
  await screen.findByRole("heading", { name: "Sources & coverage" });
  const before = queryClient.getQueryData(["runtime"]);
  const late = runtime("obsolete-paused-native-result");
  await act(async () => {
    onlineManager.setOnline(true);
    await Promise.race([nativeStarted, new Promise<void>((resolve) => setTimeout(resolve, 150))]);
    if (nativeCalls) { finish(json(late)); await deferred; await Promise.resolve(); await Promise.resolve(); }
  });
  if (nativeCalls) await waitFor(() => expect(queryClient.getMutationCache().getAll().some((mutation) => mutation.state.status === "success")).toBe(true));
  expect.soft(nativeCalls).toBe(0);
  expect.soft(queryClient.getQueryData(["runtime"])).toBe(before);
  expect.soft(screen.queryByText("obsolete-paused-native-result")).not.toBeInTheDocument();
});

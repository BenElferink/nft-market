import { cleanup, render, screen } from "@testing-library/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { Screen } from "./screens";
import { queryClient } from "./api";
import { ViewStateProvider } from "./ViewState";

function Location() {
  const location = useLocation();
  return (
    <output aria-label="Current URL">
      {location.pathname + location.search + location.hash}
    </output>
  );
}
afterEach(() => {
  cleanup();
  queryClient.clear();
  vi.unstubAllGlobals();
});
function setup(url: string) {
  const fetcher = vi.fn(
    async (input: string) =>
      new Response(
        JSON.stringify(
          input === "/api/v1/session"
            ? { authenticated: true }
            : input === "/api/v1/runtime"
              ? {
                  schemaVersion: 1,
                  platform: "render",
                  readOnly: true,
                  sources: {},
                }
              : {
                  status: "partial",
                  data: {
                    tipStatus: "unavailable",
                    tipReason: "No node head observed",
                    queues: [],
                    catalog: [],
                  },
                },
        ),
        { headers: { "Content-Type": "application/json" } },
      ),
  );
  vi.stubGlobal("fetch", fetcher);
  render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[url]}>
        <App />
        <Location />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return fetcher;
}
describe("pipeline and provider focus", () => {
  it.each(["/", "/overview", "/infrastructure"])(
    "opens a fresh Pipeline from %s and discards legacy selection queries",
    async (path) => {
      const fetcher = setup(path + "?stage=stage%3Acatalog&node=old-selection#pipeline");
      expect(
        await screen.findByRole("heading", { name: "Pipeline" }),
      ).toBeInTheDocument();
      expect(screen.getByLabelText("Current URL")).toHaveTextContent(/^\/indexers$/);
      expect(fetcher.mock.calls.some(([url]) => url.startsWith("/api/v1/pipeline/") || url.includes("old-selection"))).toBe(false);
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(screen.getByRole("navigation").querySelectorAll("a")).toHaveLength(
        4,
      );
      expect(
        screen.queryByRole("link", { name: "Render" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("link", { name: "Overview" }),
      ).not.toBeInTheDocument();
      expect(
        fetcher.mock.calls.some(
          ([url]) => url === "/api/v1/database" || url === "/api/v1/sources",
        ),
      ).toBe(false);
    },
  );
  it("preserves old Sources bookmarks on the focused Providers page", async () => {
    setup("/sources");
    expect(
      await screen.findByRole("heading", { name: "Providers" }),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Current URL")).toHaveTextContent(/^\/providers$/);
    expect(
      await screen.findByRole("region", { name: "Provider admission" }),
    ).toHaveTextContent("Values remain unknown");
    expect(screen.queryByText("Render service layout")).not.toBeInTheDocument();
  });
  it("discards database query selections instead of reopening old details", async () => {
    setup("/database?tab=storage&dbRelation=old-relation&detail=tables#diagnostics");
    expect(await screen.findByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByLabelText("Current URL")).toHaveTextContent(/^\/database$/);
    expect(screen.queryByRole("complementary", { name: "Selected resource details" })).not.toBeInTheDocument();
    expect(screen.queryByRole("complementary", { name: "Selected database relation" })).not.toBeInTheDocument();
  });

  it("discloses a truncated detail source without suggesting its final page is exhaustive", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async (input: string) =>
          new Response(
            JSON.stringify(
              input.startsWith("/api/v1/details/")
                ? { items: [{ pid: 42 }], truncated: true, nextCursor: null }
                : { status: "ok", data: {} },
            ),
            { headers: { "Content-Type": "application/json" } },
          ),
      ),
    );
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/database"]}>
          <ViewStateProvider initial={{ detail: { kind: "sessions", entity: "", cursor: "" } }}>
            <Screen name="database" />
          </ViewStateProvider>
          <Location />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(
      await screen.findByText(
        /Other records may exist outside the retained sample/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("End of this source sample")).toBeInTheDocument();
    expect(screen.getByLabelText("Current URL")).toHaveTextContent(/^\/database$/);
  });
});

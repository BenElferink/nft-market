import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Overview, RenderLayout } from "./Overview";
import { App } from "./App";
import { Screen } from "./screens";
import { queryClient, type ResponseFor } from "./api";

afterEach(() => {
  cleanup();
  queryClient.clear();
  vi.unstubAllGlobals();
});
function overview(
  data: Record<string, unknown>,
  status = "partial",
  runtime?: ResponseFor<"/api/v1/runtime">,
) {
  render(
    <MemoryRouter>
      <Overview
        observation={{ status, sampledAt: "2026-01-01T00:00:00Z", data }}
        runtime={runtime}
      />
    </MemoryRouter>,
  );
}
function metric(name: string) {
  return within(screen.getByText(name).closest("article")!);
}

describe("Render overview", () => {
  it("reads runtime recovery evidence only when the database Durability tab opens", async () => {
    const fetcher = vi.fn(async (input: string) => new Response(JSON.stringify(
      input === "/api/v1/runtime"
        ? { schemaVersion: 1, platform: "render", readOnly: true, sources: { renderRecovery: { source: "render-native", status: "unavailable", data: null } } }
        : { source: "postgresql", status: "ok", data: {} }
    ), { headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/database"]}><Screen name="database" /></MemoryRouter></QueryClientProvider>);
    await screen.findByRole("tab", { name: "Durability" });
    expect(fetcher.mock.calls.filter(([url]) => url === "/api/v1/runtime")).toHaveLength(0);
    expect(screen.queryByRole("region", { name: "Render recovery evidence" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Durability" }));
    expect(await screen.findByRole("region", { name: "Render recovery evidence" })).toHaveTextContent("Values remain unknown");
    expect(fetcher.mock.calls.filter(([url]) => url === "/api/v1/runtime")).toHaveLength(1);
    fireEvent.click(screen.getByRole("tab", { name: "Storage" }));
    expect(screen.queryByRole("region", { name: "Render recovery evidence" })).not.toBeInTheDocument();
  });
  it("preserves measured zero and incomplete counts without inventing totals", () => {
    overview({
      historyCoveredSlot: 0,
      historyAcceptedSlot: 24,
      chainSlot: 10,
      historyLagSlots: null,
      catalog: [{ policies: 0 }],
      queues: [{ ready: 0, parkedFailures: 0 }],
    });
    expect(
      metric("History covered through").getByText("0"),
    ).toBeInTheDocument();
    expect(metric("Ready queue work").getByText("0")).toBeInTheDocument();
    expect(metric("Catalog policies").getByText("0")).toBeInTheDocument();
    expect(screen.getByText("Unknown slots")).toBeInTheDocument();
    expect(
      screen.getByText(/Standby and request-only operation cannot be inferred/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Inspect pipeline" }),
    ).toHaveAttribute("href", "/indexers");
  });
  it.each([
    {},
    { queues: [], catalog: [] },
    { queues: [{ ready: 3 }, { ready: null }], catalog: [{ policies: null }] },
  ])("keeps missing or partial counters unknown: %j", (data) => {
    overview(data);
    expect(metric("Ready queue work").getByText("Unknown")).toBeInTheDocument();
    expect(metric("Catalog policies").getByText("Unknown")).toBeInTheDocument();
    expect(
      metric("Parked queue failures").getByText("Unknown"),
    ).toBeInTheDocument();
  });
  it("labels retained readiness and pipeline progress as historical", () => {
    overview({ historyCoveredSlot: 12 }, "stale", {
      schemaVersion: 1,
      platform: "render",
      readOnly: true,
      sources: {
        workers: {
          status: "stale",
          source: "postgresql-worker-snapshots",
          reason: "Worker observations are older than 45 seconds",
          sampledAt: "2026-01-01T00:00:00Z",
          checkedAt: "2026-01-02T00:00:00Z",
          data: {
            items: [
              {
                observedAt: "2026-01-01T00:00:00Z",
                data: {
                  ready: true,
                  goMemoryBytes: 1024,
                  sqlConnections: 0,
                  sqlMaxConnections: 4,
                },
              },
            ],
          },
        },
      },
    });
    expect(screen.getByText(/not current progress/)).toBeInTheDocument();
    expect(
      screen.getByText(/does not establish current readiness/),
    ).toBeInTheDocument();
    expect(screen.getByText("1 KiB")).toBeInTheDocument();
    expect(screen.getByText("0 / 4")).toBeInTheDocument();
  });
  it("describes configured roles without fabricating service health or requesting native data", () => {
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    render(<RenderLayout />);
    for (const role of ["api", "broker", "authorizer", "console", "backup"])
      expect(screen.getByText(`nft-market-${role}`)).toBeInTheDocument();
    expect(
      screen.getByText(/no live status or instance inventory/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Open Render dashboard" }),
    ).toHaveAttribute("href", "https://dashboard.render.com");
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(fetcher).not.toHaveBeenCalled();
  });
  it("opens overview at the root and reads only shared existing same-origin endpoints", async () => {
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
                : { status: "partial", data: { queues: [{ ready: 0 }] } },
          ),
          { headers: { "Content-Type": "application/json" } },
        ),
    );
    vi.stubGlobal("fetch", fetcher);
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/"]}>
          <App />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(
      await screen.findByRole("heading", { name: "System overview" }),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("region", { name: "Indexing progress" }),
    ).toBeInTheDocument();
    expect(fetcher.mock.calls.map(([url]) => url).sort()).toEqual([
      "/api/v1/indexers",
      "/api/v1/runtime",
      "/api/v1/session",
    ]);
    expect(screen.getByRole("link", { name: "Overview" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });
  it("shows an overview source failure while keeping useful investigation links", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async (input: string) =>
          new Response(
            JSON.stringify(
              input === "/api/v1/session" ? { authenticated: true } : {},
            ),
            {
              status: input === "/api/v1/session" ? 200 : 503,
              headers: { "Content-Type": "application/json" },
            },
          ),
      ),
    );
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/overview"]}>
          <App />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findAllByRole("alert")).toHaveLength(2);
    expect(
      screen.getByRole("link", { name: /Database SQL activity/ }),
    ).toHaveAttribute("href", "/database");
    expect(
      metric("History covered through").getByText("Unknown"),
    ).toBeInTheDocument();
  });
});

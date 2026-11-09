import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { queryClient, type ResponseFor } from "./api";
import { ControlRoom } from "./ControlRoom";
import { ProviderFocus } from "./ProviderFocus";
import { ThemeToggle } from "./Theme";
import { recent } from "./format";

function runtime(): ResponseFor<"/api/v1/runtime"> {
  const at = new Date().toISOString();
  return {
    schemaVersion: 1,
    platform: "render",
    readOnly: true,
    sources: {
      provider: {
        status: "ok",
        source: "postgresql-shared-admission",
        sampledAt: at,
        checkedAt: at,
        reason: "",
        data: {
          items: [
            {
              network: "mainnet",
              provider: "ogmios",
              active_sessions: 0,
              waiting_sessions: 2,
              blocked_expired_sessions: 1,
              protocol_calls: 20,
              stream_events: 3,
              secret: "PRIVATE_SENTINEL",
            },
            {
              network: "mainnet",
              provider: "kupo",
              requests_admitted: 0,
              protocol_calls: 0,
              stream_events: 0,
            },
            {
              network: "preview",
              provider: "ogmios",
              active_sessions: 1,
              waiting_sessions: 0,
              blocked_expired_sessions: 0,
              protocol_calls: 9,
              stream_events: 0,
            },
          ],
        },
      },
      workers: {
        status: "partial",
        source: "postgresql-worker-snapshots",
        sampledAt: at,
        checkedAt: at,
        reason: "",
        data: {
          items: [{ state: "partial", observedAt: at, data: { ready: false } }],
        },
      },
    },
  };
}
function wrap(element: React.ReactNode) {
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>{element}</MemoryRouter>
    </QueryClientProvider>,
  );
}
afterEach(() => {
  cleanup();
  queryClient.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  delete document.documentElement.dataset.theme;
});

describe("visual provider summaries", () => {
  function recovery(data: ReturnType<typeof runtime>, network = "mainnet") {
    const source = data.sources.provider;
    data.sources.providerRecovery = {
      ...source,
      data: {
        schemaVersion: 1,
        scope: "latest-100-episodes",
        empty: false,
        truncated: false,
        episodeLimit: 100,
        episodeDetailsLimit: 20,
        attemptLimit: 5,
        summary: [
          { network, openEpisodes: 1, retrying: 0, escalated: 1, resolved: 0 },
        ],
        episodes: [],
        providerDeferredJobs: { observed: 0, limit: 100, truncated: false },
      },
    };
  }
  it("preserves historical recovery after a fresh parent collection failure", () => {
    const data = runtime();
    recovery(data);
    data.sources.providerRecovery.status = "partial";
    data.sources.providerRecovery.reason =
      "The latest pipeline observation failed; recovery values below are historical";
    wrap(<ProviderFocus data={data} />);
    expect(
      screen.getByText(
        "Historical sample. Current recovery remains unverified.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(data.sources.providerRecovery.reason, {
        selector: ".recovery-source-reason",
      }),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(
        "Recovery is pending. Stored deadlines coordinate automatic retries.",
      ),
    ).not.toBeInTheDocument();
  });
  it("surfaces escalation and recovery-only networks when admission is unavailable", () => {
    const data = runtime();
    recovery(data, "preview");
    data.sources.provider.status = "unavailable";
    data.sources.provider.data = null;
    wrap(<ProviderFocus data={data} />);
    fireEvent.change(screen.getByLabelText("Provider network"), {
      target: { value: "preview" },
    });
    expect(
      screen.getByRole("heading", { name: "Recovery needs attention" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "Escalated episodes need attention. Bounded automatic retries continue.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Escalated", { selector: "dt" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("article", { name: "Ogmios admission" }),
    ).toHaveTextContent("No matching observation");
  });
  it("separates observed zero, missing providers and blocked sessions without leaking fields", () => {
    wrap(<ProviderFocus data={runtime()} />);
    const ogmios = within(
      screen.getByRole("article", { name: "Ogmios admission" }),
    );
    expect(ogmios.getByText("Recovery pending")).toBeInTheDocument();
    expect(ogmios.getByText("0")).toBeInTheDocument();
    expect(
      screen.getByRole("article", { name: "UTxORPC admission" }),
    ).toHaveTextContent("No matching observation");
    expect(
      screen.getByRole("article", { name: "Kupo admission" }),
    ).toHaveTextContent("0requests admitted");
    expect(screen.queryByText("PRIVATE_SENTINEL")).not.toBeInTheDocument();
    expect(
      screen.getByText("Recovery has no valid observation for this network."),
    ).toBeInTheDocument();
  });
  it("changes the network locally and keeps unmatched data unknown", () => {
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    wrap(<ProviderFocus data={runtime()} />);
    fireEvent.change(screen.getByLabelText("Provider network"), {
      target: { value: "preview" },
    });
    const ogmios = within(
      screen.getByRole("article", { name: "Ogmios admission" }),
    );
    expect(ogmios.getByText("Observed")).toBeInTheDocument();
    expect(ogmios.getByText("9")).toBeInTheDocument();
    expect(
      screen.getByRole("article", { name: "Kupo admission" }),
    ).toHaveTextContent("Unknownrequests admitted");
    expect(fetcher).not.toHaveBeenCalled();
  });
  it.each(["stale", "cached-error"])(
    "marks %s admission as historical while retaining original counts",
    (mode) => {
      const data = runtime();
      if (mode === "stale")
        data.sources.provider.sampledAt = new Date(
          Date.now() - 120_000,
        ).toISOString();
      wrap(
        <ProviderFocus
          data={data}
          error={mode === "cached-error" ? "Refresh failed" : undefined}
        />,
      );
      const ogmios = within(
        screen.getByRole("article", { name: "Ogmios admission" }),
      );
      expect(ogmios.getByText("Historical")).toBeInTheDocument();
      expect(ogmios.getByText("20")).toBeInTheDocument();
      expect(ogmios.queryByText("Recovery pending")).not.toBeInTheDocument();
    },
  );
});

describe("unified workspace", () => {
  it("loads shared pipeline/provider evidence once and leaves diagnostics and hierarchy on demand", async () => {
    const fetcher = vi.fn(
      async (url: string) =>
        new Response(
          JSON.stringify(
            url.includes("runtime")
              ? runtime()
              : {
                  status: "partial",
                  data: { tipStatus: "unavailable", queues: [] },
                },
          ),
          { status: 200 },
        ),
    );
    vi.stubGlobal("fetch", fetcher);
    wrap(<ControlRoom focus="indexers" />);
    expect(
      await screen.findByRole("heading", { name: "Waiting on a dependency" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: "Pipeline" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: "Providers" }),
    ).toBeInTheDocument();
    expect(
      fetcher.mock.calls.filter(([url]) => url === "/api/v1/runtime"),
    ).toHaveLength(1);
    expect(
      fetcher.mock.calls.some(([url]) =>
        /database|failures|pipeline\/(node|children)/.test(url),
      ),
    ).toBe(false);
    expect(
      screen.getByRole("button", { name: "Explore pipeline" }),
    ).toHaveAttribute("aria-expanded", "false");
  });
  it("does not call a retained old worker ready", async () => {
    const data = runtime();
    data.sources.workers.data = {
      items: [
        {
          state: "ok",
          observedAt: new Date(Date.now() - 120_000).toISOString(),
          data: { ready: true },
        },
      ],
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async (url: string) =>
          new Response(
            JSON.stringify(
              url.includes("runtime") ? data : { status: "partial", data: {} },
            ),
            { status: 200 },
          ),
      ),
    );
    wrap(<ControlRoom focus="indexers" />);
    await screen.findByRole("article", { name: "Ogmios admission" });
    expect(screen.getByText("Readiness unknown")).toBeInTheDocument();
    expect(
      screen.queryByRole("heading", { name: "Your index, in motion" }),
    ).not.toBeInTheDocument();
  });
});

describe("appearance and evidence clocks", () => {
  it("stores only an explicitly changed theme and restores it across mounts", () => {
    const first = render(<ThemeToggle />);
    expect(localStorage.length).toBe(0);
    fireEvent.click(
      screen.getByRole("button", { name: "Switch to light theme" }),
    );
    expect(document.documentElement.dataset.theme).toBe("light");
    expect(localStorage.getItem("aggro-console-theme-v1")).toBe("light");
    first.unmount();
    render(<ThemeToggle />);
    expect(
      screen.getByRole("button", { name: "Switch to dark theme" }),
    ).toBeInTheDocument();
  });
  it("keeps the theme control functional when storage is unavailable", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    render(<ThemeToggle />);
    fireEvent.click(
      screen.getByRole("button", { name: "Switch to light theme" }),
    );
    expect(document.documentElement.dataset.theme).toBe("light");
  });
  it("rejects missing, invalid, stale and future worker clocks", () => {
    for (const value of [
      null,
      "bad",
      new Date(Date.now() - 60_000).toISOString(),
      new Date(Date.now() + 60_000).toISOString(),
    ])
      expect(recent(value, 45_000)).toBe(false);
    expect(recent(new Date().toISOString(), 45_000)).toBe(true);
  });
});

import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { QueryClientProvider } from "@tanstack/react-query";
import { App } from "./App";
import { queryClient, request } from "./api";
import { DataContent, Metric, Observation, Value } from "./components";
import { chartPoints, History } from "./history";
import { format } from "./format";
import { Screen, workloadTotals } from "./screens";

function wrap(element: React.ReactNode, url = "/overview") {
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[url]}>{element}</MemoryRouter>
    </QueryClientProvider>,
  );
}
const observation = (data: unknown, status = "ok") => ({
  source: "local-test",
  status,
  sampledAt: new Date().toISOString(),
  lastSuccessAt: null,
  intervalSeconds: 15,
  reason: status === "stale" ? "Source temporarily unavailable" : "",
  data,
});
function json(value: unknown, status = 200, headers = {}) {
  return new Response(JSON.stringify(value), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}
beforeEach(() => {
  queryClient.clear();
  vi.restoreAllMocks();
});
afterEach(() => {
  queryClient.clear();
  vi.unstubAllGlobals();
});

describe("evidence semantics", () => {
  it("distinguishes unknown values from observed zero", () => {
    render(
      <>
        <Metric title="Unknown metric" value={null} />
        <Metric title="Known zero" value={0} />
      </>,
    );
    expect(screen.getByText("Unknown")).toBeInTheDocument();
    expect(screen.getByText("0")).toBeInTheDocument();
    expect(format(Number.NaN)).toBe("Unknown");
  });
  it("renders maintenance counters as numbers and maintenance timestamps as dates", () => {
    const { container } = render(
      <>
        <Value field="modifiedSinceAnalyze" value={123456} />
        <Value field="insertsSinceVacuum" value={0} />
        <Value field="lastAnalyze" value="2026-10-18T10:00:00Z" />
        <Value field="lastAutovacuum" value="2026-10-18T11:00:00Z" />
      </>,
    );
    expect(screen.getByText("123,456")).toBeInTheDocument();
    expect(screen.getByText("0")).toBeInTheDocument();
    expect(container.querySelectorAll("time")).toHaveLength(2);
    expect(container.querySelector("time")?.dateTime).toBe("2026-10-18T10:00:00.000Z");
  });
  const activeContainer = {
    cpuCores: 0.25,
    memoryBytes: 128 * 1024 * 1024,
    cpuRequestCores: 0.5,
    cpuLimitCores: 1,
    memoryRequestBytes: 256 * 1024 * 1024,
    memoryLimitBytes: 512 * 1024 * 1024,
  };
  const podFixture = {
    workloads: [
      { name: "active-owner", pods: 1, cpuCores: 999 },
      { name: "zero-replica-controller", pods: 0, cpuCores: null },
      { name: "completed-migration", pods: 1, cpuCores: null },
    ],
    pods: [
      {
        name: "active-pod",
        phase: "Running",
        ready: true,
        containers: [activeContainer],
      },
      {
        name: "migration-job",
        phase: "Succeeded",
        ready: false,
        containers: [{ cpuCores: null }],
      },
      {
        name: "failed-job",
        phase: "Failed",
        ready: false,
        containers: [{ ...activeContainer, cpuCores: 50 }],
      },
    ],
  };
  it("totals active pod containers once and excludes terminal jobs and empty controllers", () => {
    expect(workloadTotals(podFixture)).toEqual({
      ...activeContainer,
      pods: 3,
      readyPods: 1,
    });
  });
  it("preserves unknown active metrics, real zero and missing versus empty inventory", () => {
    const incomplete = workloadTotals({
      pods: [
        {
          phase: "Running",
          containers: [
            activeContainer,
            { ...activeContainer, cpuCores: null, memoryRequestBytes: null },
          ],
        },
      ],
    });
    expect(incomplete.cpuCores).toBeNull();
    expect(incomplete.memoryRequestBytes).toBeNull();
    expect(incomplete.memoryBytes).toBe(activeContainer.memoryBytes * 2);
    expect(incomplete.cpuLimitCores).toBe(2);
    expect(
      workloadTotals({
        pods: [
          {
            phase: "Pending",
            containers: [{ ...activeContainer, cpuCores: 0, memoryBytes: 0 }],
          },
        ],
      }),
    ).toMatchObject({ cpuCores: 0, memoryBytes: 0 });
    expect(workloadTotals({}).cpuCores).toBeNull();
    expect(workloadTotals({ pods: [] })).toEqual({
      cpuCores: 0,
      memoryBytes: 0,
      cpuRequestCores: 0,
      cpuLimitCores: 0,
      memoryRequestBytes: 0,
      memoryLimitBytes: 0,
      pods: 0,
      readyPods: 0,
    });
    expect(
      workloadTotals({
        pods: [
          { phase: "Succeeded", containers: [] },
          { phase: "Failed", containers: null },
        ],
      }).cpuCores,
    ).toBe(0);
    expect(
      workloadTotals({ pods: [{ phase: "Running", containers: [] }] }).cpuCores,
    ).toBeNull();
    expect(
      workloadTotals({ pods: [{ phase: "Pending" }] }).memoryBytes,
    ).toBeNull();
  });
  it.each(["infrastructure"] as const)(
    "renders active-container resource totals on %s",
    async (name) => {
      vi.stubGlobal(
        "fetch",
        vi.fn(async (input: string) =>
          input.includes("history")
            ? json({ points: [] })
            : json(observation(podFixture)),
        ),
      );
      wrap(<Screen name={name} />, `/${name}`);
      const cpu = await screen.findByText("CPU / requested");
      expect(cpu.closest("article")).toHaveTextContent("0.25 cores");
      expect(cpu.closest("article")).toHaveTextContent(
        "0.5 cores requested · active containers",
      );
      expect(
        screen.getByText("Memory / requested").closest("article"),
      ).toHaveTextContent("128 MiB");
      expect(
        screen.getByText("Memory / requested").closest("article"),
      ).toHaveTextContent("256 MiB requested · active containers");
    },
  );
  it("preserves stale last-good evidence and its reason", () => {
    render(
      <Observation
        title="Database evidence"
        value={observation({ connections: 0 }, "stale")}
      />,
    );
    expect(screen.getByText("Stale")).toBeInTheDocument();
    expect(
      screen.getByText("Source temporarily unavailable"),
    ).toBeInTheDocument();
    expect(screen.getByText("0")).toBeInTheDocument();
    expect(screen.getByText(/Last success/)).toHaveTextContent("No sample");
  });
  it("escapes source strings and renders nested container evidence", () => {
    const markup = '<img src=x onerror="alert(1)">';
    const { container } = render(
      <DataContent
        data={{
          image: markup,
          containers: [
            { name: "chain", reason: "OOMKilled", memoryBytes: null },
          ],
        }}
      />,
    );
    expect(screen.getByText(markup)).toBeInTheDocument();
    expect(container.querySelector("img")).toBeNull();
    expect(screen.getByText("OOMKilled")).toBeInTheDocument();
  });
});
describe("bounded history", () => {
  it.each(["constructor", "toString", "__proto__"])(
    "falls back safely for inherited history source %s",
    async (entity) => {
      const fetcher = vi.fn(async () => json({ points: [] }));
      vi.stubGlobal("fetch", fetcher);
      wrap(
        <History defaultEntity="kubernetes" />,
        `/overview?historyEntity=${encodeURIComponent(entity)}`,
      );
      expect(screen.getByRole("combobox", { name: "Source" })).toHaveValue(
        "kubernetes",
      );
      expect(screen.getByRole("combobox", { name: "Metric" })).toHaveValue(
        "cpuCores",
      );
      expect(
        await screen.findByText(/No valid samples for this metric/),
      ).toBeInTheDocument();
      expect(fetcher).toHaveBeenCalledWith(
        expect.stringContaining("entity=kubernetes"),
        expect.anything(),
      );
    },
  );

  const sample = (seconds: number, value: unknown) => ({
    sampledAt: new Date(1_800_000_000_000 + seconds * 1000).toISOString(),
    data: { transactionsCommitted: value, cpuCores: value },
  });
  it("breaks the chart across missing samples and counter resets", () => {
    const points = chartPoints(
      [sample(0, 5), sample(15, 8), sample(30, 9), sample(180, 2)],
      "transactionsCommitted",
    );
    expect(points.map((point) => point.state)).toContain("Sample gap");
    expect(points.map((point) => point.state)).toContain("Counter reset");
    expect(points.filter((point) => point.value === null)).toHaveLength(2);
  });
  it("keeps gauge declines continuous and null metrics unknown", () => {
    const points = chartPoints(
      [sample(0, 5), sample(15, 2), sample(30, null)],
      "cpuCores",
    );
    expect(points.map((point) => point.state)).toEqual([
      "Observed",
      "Observed",
      "Unavailable",
    ]);
  });
});
describe("navigation and source screens", () => {
  it("restores filters and selected resource details from a deep link", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) =>
        input.includes("/details/")
          ? json({
              items: [
                {
                  name: "chain",
                  kind: "StatefulSet",
                  image: "registry/chain@sha256:abc",
                },
              ],
              nextCursor: null,
            })
          : input.includes("history")
            ? json({ points: [] })
            : json(
                observation({
                  workloads: [
                    {
                      name: "chain",
                      namespace: "cardano",
                      kind: "StatefulSet",
                      cpuCores: null,
                    },
                    { name: "public", namespace: "public", kind: "Deployment" },
                  ],
                  pods: [],
                  nodes: [],
                  pvcs: [],
                  events: [],
                }),
              ),
      ),
    );
    wrap(
      <Screen name="infrastructure" />,
      "/infrastructure?q=chain&detail=workloads&entity=chain",
    );
    expect(
      await screen.findByRole("heading", { name: "Workloads / evidence" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("searchbox")).toHaveValue("chain");
    expect(
      await screen.findByText("registry/chain@sha256:abc"),
    ).toBeInTheDocument();
    expect(screen.queryByText("Deployment")).not.toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Close resource details" }),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole("complementary", {
          name: "Selected resource details",
        }),
      ).not.toBeInTheDocument(),
    );
  });
  it("keeps database volume capacity visible independently of exporter failures without fetching infrastructure", async () => {
    const fetcher = vi.fn(async (input: string) =>
      input.includes("exporter")
        ? json({}, 503)
        : input.includes("database/storage")
          ? json(
              observation({
                volumes: [{ name: "pg-data", capacityBytes: 1073741824 }],
              }),
            )
          : input.includes("history")
            ? json({ points: [] })
            : json(
                observation({
                  logicalBytes: 500,
                  connections: 4,
                  capabilities: { status: "ok" },
                  storage: { tables: [], indexes: [], coverage: {} },
                }),
              ),
    );
    vi.stubGlobal("fetch", fetcher);
    wrap(<Screen name="database" />, "/database?tab=storage");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "could not load this source",
    );
    expect(await screen.findByText("pg-data")).toBeInTheDocument();
    expect(screen.getByText("1 GiB")).toBeInTheDocument();
    expect(
      fetcher.mock.calls.some(([url]) => url.includes("infrastructure")),
    ).toBe(false);
  });
  it("shows source records from the actual sources response wrapper", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        json({
          data: {
            sources: [
              { section: "exporter", ...observation(null, "unsupported") },
            ],
          },
        }),
      ),
    );
    wrap(<Screen name="sources" />, "/sources");
    expect(await screen.findByText("Unsupported")).toBeInTheDocument();
    expect(screen.getByText("exporter")).toBeInTheDocument();
  });
  it("keeps Failures pipeline-only and links the operator guide without loading Kubernetes", async () => {
    const fetcher = vi.fn(async () => json({}, 503));
    vi.stubGlobal("fetch", fetcher);
    wrap(<Screen name="failures" />, "/failures");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "could not load this source",
    );
    expect(
      screen.queryByRole("heading", { name: "Kubernetes warnings" }),
    ).not.toBeInTheDocument();
    expect(fetcher.mock.calls).toHaveLength(1);
    expect(
      screen.getByRole("link", { name: "Open operator runbook" }),
    ).toHaveAttribute(
      "href",
      "https://github.com/BenElferink/nft-market/blob/main/docs/gke.md",
    );
  });
  it("paginates the main failure table through the URL and shows queue parked state", async () => {
    const fetcher = vi.fn(async (input: string) =>
      input.includes("infrastructure")
        ? json(observation({ events: [], eventsOmitted: 0 }))
        : json({
            items: [
              {
                source: "queue",
                queue: "market-indexer",
                parked: true,
                reason: input.includes("cursor=")
                  ? "queue_retryable"
                  : "queue_parked",
                entity_key: "job-1",
              },
            ],
            nextCursor: input.includes("cursor=") ? null : "bmV4dA",
          }),
    );
    vi.stubGlobal("fetch", fetcher);
    wrap(<Screen name="failures" />, "/failures");
    expect(await screen.findByText("queue_parked")).toBeInTheDocument();
    expect(
      screen.getByRole("columnheader", { name: "Source" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("columnheader", { name: "Queue" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("columnheader", { name: "Parked" }),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Next failure page" }));
    expect(await screen.findByText("queue_retryable")).toBeInTheDocument();
    expect(
      fetcher.mock.calls.some(([url]) => url.includes("cursor=bmV4dA")),
    ).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "First failure page" }));
    expect(await screen.findByText("queue_parked")).toBeInTheDocument();
  });
  it("shows actual retained history separately from the seven-day retention target", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        json({
          data: {
            sources: [
              {
                section: "kubernetes",
                ...observation(null),
                historyCoverage: {
                  status: "available",
                  oldestAt: "2026-10-18T10:00:00Z",
                  newestAt: "2026-10-18T11:00:00Z",
                  points: 61,
                  retentionSeconds: 604800,
                  cadenceSeconds: 60,
                },
              },
              {
                section: "exporter",
                ...observation(null, "unsupported"),
                historyCoverage: {
                  status: "available",
                  oldestAt: null,
                  newestAt: null,
                  points: 0,
                  retentionSeconds: 604800,
                  cadenceSeconds: 60,
                },
              },
            ],
          },
        }),
      ),
    );
    wrap(<Screen name="sources" />, "/sources");
    expect(
      await screen.findByRole("heading", {
        name: "History coverage / retained samples",
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByText("1h 0m between oldest and newest"),
    ).toBeInTheDocument();
    expect(screen.getAllByText("7 days")).toHaveLength(2);
    expect(screen.getByText("61")).toBeInTheDocument();
    expect(screen.getByText("0")).toBeInTheDocument();
    expect(screen.getByText("History has not accumulated")).toBeInTheDocument();
    expect(
      screen.getByText(
        /retention target does not guarantee a complete history/,
      ),
    ).toBeInTheDocument();
  });
});
describe("private session", () => {
  it("uses same-origin cookies, blocks rapid attempts after 429, and stores no password", async () => {
    const fetcher = vi.fn(async (_url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({}, 429, { "Retry-After": "45" })
        : json({}, 401),
    );
    vi.stubGlobal("fetch", fetcher);
    wrap(<App />);
    const input = await screen.findByLabelText("Owner password");
    fireEvent.change(input, { target: { value: "never-persist-this" } });
    fireEvent.click(screen.getByRole("button", { name: /Enter control room/ }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Too many attempts",
    );
    expect(screen.getByRole("button", { name: /Try again in/ })).toBeDisabled();
    expect(input).toHaveValue("");
    const post = fetcher.mock.calls.find(([, init]) => init?.method === "POST");
    expect(post?.[1]?.credentials).toBe("same-origin");
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
  });
  it("clears cached private data on unauthorized responses", async () => {
    queryClient.setQueryData(["private-evidence"], { secret: "test" });
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => json({}, 401)),
    );
    await expect(request("/api/v1/overview")).rejects.toMatchObject({
      status: 401,
    });
    expect(queryClient.getQueryData(["private-evidence"])).toBeUndefined();
  });
});

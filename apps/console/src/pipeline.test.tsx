import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router";
import { QueryClientProvider } from "@tanstack/react-query";
import { App } from "./App";
import { ViewStateProvider, type ViewState } from "./ViewState";
import { queryClient } from "./api";
import { Screen } from "./screens";
import { Pipeline } from "./Pipeline";
import { chartPoints, History } from "./history";
import type { components } from "./schema";

type Node = components["schemas"]["PipelineNode"];
const node = (
  id: string,
  kind: string,
  label: string,
  state = "active",
  hasChildren = false,
  details = {},
): Node => ({
  id,
  kind,
  label,
  state,
  hasChildren,
  metrics: { ready: 2, leased: 1 },
  relations: [],
  details,
});
const stages = [
  "history",
  "repair",
  "catalog",
  "market",
  "datum",
  "resync",
].map((key) =>
  node(
    `stage:${key}`,
    "stage",
    key[0].toUpperCase() + key.slice(1),
    "active",
    true,
  ),
);
const shard = node("p1.shard-opaque", "shard", "Shard 0", "active", true);
const policy = node(
  "p1.policy-opaque",
  "policy",
  "Collector policy",
  "incomplete",
  true,
);
const window = node(
  "p1.window-opaque",
  "window",
  "Policy window",
  "active",
  true,
);
const job = {
  ...node("p1.job-opaque", "job", "Catalog job", "ready", false, {
    queue: "catalog",
    attempts: 3,
    safeReason: '<img src=x onerror="alert(1)">',
  }),
  relations: [{ id: policy.id, kind: "policy", label: "Policy dependency" }],
};
const observation = (data: unknown, status = "ok") => ({
  source: "postgresql",
  status,
  sampledAt: new Date().toISOString(),
  lastSuccessAt: new Date().toISOString(),
  intervalSeconds: 15,
  reason: "",
  data,
});
const pipeline = {
  topology: {
    stages,
    edges: [
      {
        from: "stage:history",
        to: "stage:catalog",
        label: "Verified coverage",
      },
      { from: "stage:market", to: "stage:datum", label: "Datum dependencies" },
    ],
  },
  historyAcceptedSlot: 200,
  historyCoveredSlot: 190,
  stableTargetSlot: 210,
  historyLagSlots: 20,
  queues: [{ ready: 2, parkedFailures: 0 }],
};
const database = {
  database: "aggro",
  logicalBytes: 1024,
  connections: 3,
  capabilities: {
    status: "ok",
    activity: "available",
    statementStatistics: "unsupported",
  },
  storage: {
    tables: [
      {
        key: "public.assets",
        schemaname: "public",
        relname: "assets",
        totalBytes: 1024,
      },
    ],
    indexes: [],
    coverage: {
      tablesTotal: 1,
      tablesReturned: 1,
      indexesTotal: 0,
      indexesReturned: 0,
      truncated: false,
    },
    topRelations: [
      { key: "public.assets", kind: "table", bytes: 1024, scans: 4 },
    ],
  },
  maintenance: {
    databaseXidAge: 60,
    autovacuumFreezeMaxAge: 200000000,
    tables: [],
    vacuumProgress: [],
    analyzeProgress: [],
  },
  durability: {
    wal: { records: 2, bytes: 10, writeMs: null },
    archiver: { archivedCount: 4 },
    replication: [],
    replicationSlots: [],
  },
};
function json(value: unknown, status = 200) {
  return new Response(JSON.stringify(value), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}
function fetcher(input: string) {
  const url = new URL(input, "http://console.test");
  if (url.pathname === "/api/v1/session")
    return Promise.resolve(
      json({
        authenticated: true,
        expiresAt: new Date(Date.now() + 600000).toISOString(),
      }),
    );
  if (url.pathname === "/api/v1/indexers")
    return Promise.resolve(json(observation(pipeline)));
  if (url.pathname === "/api/v1/database")
    return Promise.resolve(json(observation(database)));
  if (url.pathname === "/api/v1/history")
    return Promise.resolve(json({ points: [] }));
  if (url.pathname === "/api/v1/pipeline/node")
    return Promise.resolve(
      json(
        [job, policy, window, shard, ...stages].find(
          (item) => item.id === url.searchParams.get("id"),
        ),
      ),
    );
  if (url.pathname === "/api/v1/pipeline/children") {
    const parent = url.searchParams.get("parent");
    const items =
      parent === "stage:catalog"
        ? url.searchParams.has("cursor")
          ? [
              node(
                "p1.unlinked",
                "unlinked",
                "Explicit unlinked work",
                "unlinked",
              ),
            ]
          : [shard]
        : parent === shard.id
          ? [policy]
          : parent === policy.id
            ? [window]
            : parent === window.id
              ? [job]
              : [];
    return Promise.resolve(
      json({
        items,
        nextCursor:
          parent === "stage:catalog" && !url.searchParams.has("cursor")
            ? "opaque-next"
            : null,
      }),
    );
  }
  if (url.pathname === "/api/v1/database/storage")
    return Promise.resolve(
      json(
        observation({ volumes: [{ name: "pg-data", capacityBytes: 4096 }] }),
      ),
    );
  if (url.pathname === "/api/v1/database/activity")
    return Promise.resolve(
      json(
        observation({
          summary: {
            connections: 2,
            active: 1,
            idle: 1,
            idleInTransaction: 0,
            waiting: 1,
            blocked: 1,
            maxConnections: 20,
          },
          sessions: [
            {
              key: "pid-10-start-a",
              pid: 10,
              backendStart: "2026-10-19T01:00:00Z",
              state: "active",
              role: "reader",
            },
            {
              key: "pid-10-start-b",
              pid: 10,
              backendStart: "2026-10-19T02:00:00Z",
              state: "idle",
              role: "writer",
            },
          ],
          locks: [],
          blockingEdges: [
            {
              blockedPid: 10,
              blockedBackendStart: "2026-10-19T01:00:00Z",
              blockerPid: 10,
              blockerBackendStart: "2026-10-19T02:00:00Z",
              blockerKind: "backend",
              waitSeconds: 2,
            },
          ],
          truncated: false,
          capability: { status: "available" },
        }),
      ),
    );
  return Promise.resolve(
    json(observation({ items: [], storage: {}, metrics: [] })),
  );
}
function Location() {
  const location = useLocation();
  return (
    <>
      <output aria-label="Current URL">
        {location.pathname}
        {location.search}
      </output>
    </>
  );
}
function wrap(element: React.ReactNode, url: string, initial: Partial<ViewState> = {}) {
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[url]}>
        <ViewStateProvider initial={initial}>{element}</ViewStateProvider>
        <Location />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
beforeEach(() => {
  queryClient.clear();
  vi.stubGlobal("fetch", vi.fn(fetcher));
});
afterEach(() => {
  queryClient.clear();
  vi.unstubAllGlobals();
});

describe("console navigation", () => {
  it.each([
    { count: 1234, expected: "1,234", completeness: "partial", context: "Partial catalog" },
    { count: 0, expected: "0", completeness: "complete", context: "Catalog caught up" },
    { count: null, expected: "Unknown", completeness: "unknown", context: "Catalog coverage is unknown" },
  ])("exposes policy assets in the row and inspector ($completeness)", async ({ count, expected, completeness, context }) => {
    vi.stubGlobal("fetch", vi.fn((input: string) => {
      const url = new URL(input, "http://console.test");
      const enriched = {
        ...policy,
        metrics: { cursorSlot: 99, assetUnits: count, assetIdentities: count, nftUnits: 0 },
        details: { countsSource: "storedCatalog", countsCompleteness: completeness },
      };
      if (url.pathname === "/api/v1/pipeline/node" && url.searchParams.get("id") === policy.id)
        return Promise.resolve(json(enriched));
      if (url.pathname === "/api/v1/pipeline/children" && url.searchParams.get("parent") === shard.id)
        return Promise.resolve(json({ items: [enriched], nextCursor: null }));
      return fetcher(input);
    }));
    wrap(<Screen name="indexers" />, "/indexers", { pipelineOpen: true, pipelineStage: "stage:catalog", pipelineNode: policy.id, pipelineExpanded: ["stage:catalog", shard.id] });
    const inspector = await screen.findByRole("complementary", { name: "Pipeline node inspector" });
    const assets = await within(inspector).findByRole("region", { name: "Policy assets" });
    expect(within(assets).getByText("Catalog assets").nextElementSibling).toHaveTextContent(expected);
    expect(within(assets).getByText("NFT assets").nextElementSibling).toHaveTextContent("0");
    expect(assets).toHaveTextContent(context);
    expect(assets).toHaveTextContent("not total chain supply");
    const row = (await screen.findByRole("button", { name: "Policy Collector policy" })).closest(".tree-row")!;
    expect(within(row as HTMLElement).getByText("catalog assets").parentElement).toHaveTextContent(`${expected} catalog assets`);
    expect(within(row as HTMLElement).getByText("cursor slot").parentElement).toHaveTextContent("99 cursor slot");
  });
  it("separates normal indexing from fixers while preserving branch selection and dependencies", async () => {
    wrap(<Screen name="indexers" />, "/indexers");
    const indexing = await screen.findByRole("region", {
      name: "Indexing pipeline",
    });
    const fixers = screen.getByRole("region", { name: "Fixers" });
    for (const name of ["History", "Catalog", "Market"]) {
      expect(
        within(indexing).getByRole("button", { name: `Open ${name} branch` }),
      ).toBeInTheDocument();
      expect(
        within(fixers).queryByRole("button", { name: `Open ${name} branch` }),
      ).not.toBeInTheDocument();
    }
    for (const name of ["Repair", "Datum", "Resync"]) {
      expect(
        within(fixers).getByRole("button", { name: `Open ${name} branch` }),
      ).toBeInTheDocument();
      expect(
        within(indexing).queryByRole("button", { name: `Open ${name} branch` }),
      ).not.toBeInTheDocument();
    }
    fireEvent.click(
      within(fixers).getByRole("button", { name: "Open Repair branch" }),
    );
    expect(screen.getByLabelText("Current URL")).toHaveTextContent(
      "/indexers",
    );
    await waitFor(() => expect(screen.getByRole("heading", { name: "Work hierarchy" })).toHaveFocus());
    expect(screen.getByRole("list", { name: "Hierarchy levels" })).toHaveTextContent("Repair cursorRepair jobs");
    fireEvent.click(screen.getByText("Read dependency edges (", { exact: false }));
    expect(
      screen.getByText("Datum dependencies", { exact: false }),
    ).toBeVisible();
  });

  it.each(["/", "/overview"])(
    "cleans legacy selection URLs without restoring stale views from %s",
    async (path) => {
      wrap(<App />, `${path}?stage=stage%3Acatalog&node=${job.id}`);
      expect(
        await screen.findByRole("heading", { name: "Pipeline" }),
      ).toBeInTheDocument();
      expect(screen.getByLabelText("Current URL")).toHaveTextContent(
        "/indexers",
      );
      const navigation = screen.getByRole("navigation", { name: "Console sections" });
      expect(within(navigation).getAllByRole("link").map((link) => link.getAttribute("aria-label"))).toEqual(["Pipeline", "Providers", "Failures", "Database"]);
      expect(within(navigation).getByText("Tools").closest("details")).not.toHaveAttribute("open");
      expect(navigation.querySelectorAll(":scope > a")).toHaveLength(2);
      expect(within(navigation).getByRole("link", { name: "Database" })).toBeInTheDocument();
      expect(
        screen.queryByRole("link", { name: "Overview" }),
      ).not.toBeInTheDocument();
      expect(screen.queryByText("CPU / requested")).not.toBeInTheDocument();
    },
  );
  it.each(["ok", "stale", "unavailable"])("shows the node head observation and reason for %s", async (status) => {
    const observedAt="2026-11-09T07:00:00Z";
    wrap(<Pipeline observation={observation({ ...pipeline, tipStatus: status, tipSlot: status === "unavailable" ? null : 5000, tipObservedAt: status === "unavailable" ? null : observedAt, tipReason: "Explicit node observation reason", stabilitySlots: 2160, stableTargetSlot: status === "ok" ? 2840 : null, historyLagSlots: status === "ok" ? 2650 : null })} />, "/indexers");
    const tip=within(screen.getByRole("region", { name: "Chain tip" }));
    expect(tip.getByText("Explicit node observation reason")).toBeInTheDocument();
    expect(tip.getByText(status === "ok" ? "Observed live slot" : "Last observed slot")).toBeInTheDocument();
    if(status !== "unavailable") expect(tip.getByText("5,000")).toBeInTheDocument();
    else expect(tip.getAllByText("Unknown")).toHaveLength(3);
  });
  it("distinguishes observed empty queues from unavailable queue-state metrics", async () => {
    const zeroStages = stages.map((stage) => ({
      ...stage,
      metrics:
        stage.id === "stage:catalog"
          ? { ready: 0, leased: 0, delayed: 0, exhausted: 0 }
          : { ready: 0 },
    }));
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) =>
        input.includes("indexers")
          ? json(
              observation({
                ...pipeline,
                topology: { stages: zeroStages, edges: [] },
              }),
            )
          : fetcher(input),
      ),
    );
    wrap(<Screen name="indexers" />, "/indexers", { pipelineOpen: true, pipelineStage: "stage:catalog", pipelineExpanded: ["stage:catalog"] });
    expect(
      (await screen.findAllByText(/No unfinished queue work/)).length,
    ).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: "History" }));
    expect(screen.getAllByText(/Known queue counts are zero; other states unavailable/).length).toBeGreaterThan(0);
  });
  it("shows each cursor once and does not describe known zero datum counts as gaps", async () => {
    const compactStages = stages.map(stage => ({ ...stage, metrics: { ...stage.metrics, coveredSlot: 190, acceptedUnavailable: 0, dormantJobs: 0 } }));
    vi.stubGlobal("fetch", vi.fn(async (input: string) => input.includes("indexers")
      ? json(observation({ ...pipeline, topology: { ...pipeline.topology, stages: compactStages } })) : fetcher(input)));
    wrap(<Screen name="indexers" />, "/indexers");
    const tip = within(await screen.findByRole("region", { name: "Chain tip" }));
    expect(await tip.findByText("190", { exact: true })).toBeInTheDocument();
    expect(tip.getByText("210", { exact: true })).toBeInTheDocument();
    expect(screen.getAllByText("190", { exact: true })).toHaveLength(1);
    expect(screen.queryByText(/These remain unresolved data gaps/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open History branch" })).toHaveAttribute("aria-haspopup", "dialog");
    expect(screen.getByText(/Accepted cursor 200/).closest("details")).not.toHaveAttribute("open");
  });
  it("shows dormant gaps separately and offers a dormant state filter", async () => {
    const dormantStages = stages.map((stage) => ({
      ...stage,
      state: stage.id === "stage:datum" ? "dormant" : stage.state,
      metrics: stage.id === "stage:datum"
        ? { acceptedUnavailable: 3, dormantJobs: 2, waitingJobs: 0 }
        : { ready: 0, leased: 0, delayed: 0, exhausted: 0, dormant: 2 },
    }));
    vi.stubGlobal("fetch", vi.fn(async (input: string) =>
      input.includes("indexers")
        ? json(observation({ ...pipeline, topology: { ...pipeline.topology, stages: dormantStages } }))
        : fetcher(input),
    ));
    wrap(<Screen name="indexers" />, "/indexers", { pipelineOpen: true, pipelineStage: "stage:datum", pipelineExpanded: ["stage:datum"] });
    expect(await screen.findByText(/Accepted unavailable 3 · Dormant jobs 2/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Repair" }));
    expect(screen.getAllByText(/No runnable queue work/).length).toBeGreaterThan(0);
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Datum" }));
    const filter = screen.getByRole("combobox", { name: "Filter pipeline job state" });
    expect(within(filter).getByRole("option", { name: "Dormant" })).toBeInTheDocument();
    fireEvent.change(filter, { target: { value: "dormant" } });
    expect(filter).toHaveValue("dormant");
  });
  it("shows an explicit missing topology state instead of inventing stage nodes", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) =>
        input.includes("indexers") ? json(observation({})) : fetcher(input),
      ),
    );
    wrap(<Screen name="indexers" />, "/indexers");
    expect(
      await screen.findByText(/Pipeline topology is unavailable/),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /Open Catalog branch/ }),
    ).not.toBeInTheDocument();
  });
});
describe("bounded persisted hierarchy", () => {
  it("retains mixed unlinked ancestors while filtering terminal jobs by state", async () => {
    const unlinked = node(
      "p1.unlinked-catalog",
      "unlinked",
      "Orphan work",
      "unlinked",
      true,
    );
    const orphanPolicy = node(
      "p1.orphan-policy",
      "policy",
      "Orphan policy",
      "incomplete",
      true,
    );
    const orphanWindow = node(
      "p1.orphan-window",
      "window",
      "Orphan window",
      "active",
      true,
    );
    const directReady = node(
      "p1.direct-ready",
      "job",
      "Direct ready job",
      "ready",
    );
    const directDelayed = node(
      "p1.direct-delayed",
      "job",
      "Direct delayed job",
      "delayed",
    );
    const nestedReady = node(
      "p1.nested-ready",
      "job",
      "Nested ready job",
      "ready",
    );
    const nestedDelayed = node(
      "p1.nested-delayed",
      "job",
      "Nested delayed job",
      "delayed",
    );
    const children: Record<string, Node[]> = {
      "stage:catalog": [unlinked],
      [unlinked.id]: [orphanPolicy, orphanWindow, directReady, directDelayed],
      [orphanPolicy.id]: [],
      [orphanWindow.id]: [nestedReady, nestedDelayed],
    };
    const fetch = vi.fn(async (input: string) => {
      const url = new URL(input, "http://console.test");
      if (url.pathname !== "/api/v1/pipeline/children") return fetcher(input);
      const state = url.searchParams.get("state");
      return json({
        items: (children[url.searchParams.get("parent") ?? ""] ?? []).filter(
          (item) => !state || item.state === state,
        ),
        nextCursor: null,
      });
    });
    vi.stubGlobal("fetch", fetch);
    wrap(<Screen name="indexers" />, "/indexers", { pipelineOpen: true, pipelineStage: "stage:catalog", pipelineJobState: "ready", pipelineExpanded: ["stage:catalog", unlinked.id, orphanWindow.id] });
    expect(
      await screen.findByRole("button", { name: "Job Nested ready job" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Policy Orphan policy" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Window Orphan window" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Job Direct ready job" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Job Direct delayed job" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Job Nested delayed job" }),
    ).not.toBeInTheDocument();
    const requests = fetch.mock.calls.map(
      ([input]) => new URL(input, "http://console.test"),
    );
    expect(
      requests
        .find((url) => url.searchParams.get("parent") === unlinked.id)
        ?.searchParams.has("state"),
    ).toBe(false);
    expect(
      requests
        .find((url) => url.searchParams.get("parent") === orphanWindow.id)
        ?.searchParams.get("state"),
    ).toBe("ready");
  });
  it("keeps expanded ancestors and opaque selected-node evidence in memory, retaining ancestors under job-state filters", async () => {
    const fetch = vi.fn(fetcher);
    vi.stubGlobal("fetch", fetch);
    wrap(
      <Screen name="indexers" />,
      "/indexers", { pipelineOpen: true, pipelineStage: "stage:catalog", pipelineNode: job.id, pipelineJobState: "ready", pipelineExpanded: ["stage:catalog", shard.id, policy.id, window.id] },
    );
    await screen.findByRole("button", { name: "Open Catalog branch" });
    const inspector = await screen.findByRole("complementary", {
      name: "Pipeline node inspector",
    });
    expect(
      await within(inspector).findByText("Catalog job"),
    ).toBeInTheDocument();
    expect(
      within(inspector).getByText('<img src=x onerror="alert(1)">'),
    ).toBeInTheDocument();
    expect(inspector.querySelector("img")).toBeNull();
    expect(
      await screen.findByRole("button", { name: "Policy Collector policy" }),
    ).toBeInTheDocument();
    await waitFor(() =>
      expect(
        fetch.mock.calls.some(([input]) => {
          const url = new URL(input, "http://test");
          return (
            url.searchParams.get("parent") === window.id &&
            url.searchParams.get("state") === "ready"
          );
        }),
      ).toBe(true),
    );
    expect(
      fetch.mock.calls
        .filter(
          ([input]) =>
            input.includes("pipeline/children") &&
            !input.includes(encodeURIComponent(window.id)),
        )
        .every(
          ([input]) => !new URL(input, "http://test").searchParams.has("state"),
        ),
    ).toBe(true);
    fireEvent.click(
      within(inspector).getByRole("button", { name: /Policy dependency/ }),
    );
    expect(
      await within(inspector).findByText("Collector policy"),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Current URL")).toHaveTextContent(
      "/indexers",
    );
  });
  it("closes an in-memory node selection with Escape and focuses its hierarchy", async () => {
    wrap(
      <Screen name="indexers" />,
      "/indexers", { pipelineOpen: true, pipelineStage: "stage:catalog", pipelineNode: job.id, pipelineExpanded: ["stage:catalog"] },
    );
    await screen.findByRole("button", { name: "Open Catalog branch" });
    const inspector = await screen.findByRole("complementary", {
      name: "Pipeline node inspector",
    });
    const heading = within(inspector).getByRole("heading", {
      name: "Selected evidence",
    });
    await waitFor(() => expect(heading).toHaveFocus());
    fireEvent.keyDown(heading, { key: "Escape" });
    await waitFor(() =>
      expect(
        screen.queryByRole("complementary", {
          name: "Pipeline node inspector",
        }),
      ).not.toBeInTheDocument(),
    );
    await waitFor(() =>
      expect(
        screen.getByRole("heading", { name: "Work hierarchy" }),
      ).toHaveFocus(),
    );
  });
  it("keeps branch pagination in memory with explicit first-page navigation", async () => {
    wrap(
      <Screen name="indexers" />,
      "/indexers", { pipelineOpen: true, pipelineStage: "stage:catalog", pipelineExpanded: ["stage:catalog"] },
    );
    fireEvent.click(
      await screen.findByRole("button", { name: "Next page of Catalog" }),
    );
    expect(
      await screen.findByText("Explicit unlinked work"),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Current URL")).toHaveTextContent(
      "/indexers",
    );
    fireEvent.click(screen.getByRole("button", { name: "First page of Catalog" }));
    expect(await screen.findByText("Shard 0")).toBeInTheDocument();
  });
});
describe("database workspace", () => {
  it("restores the Storage tab, keeps native capacity unknown and offers bounded full-relation browsing", async () => {
    const fetch = vi.fn(fetcher);
    vi.stubGlobal("fetch", fetch);
    wrap(
      <Screen name="database" />,
      "/database", { databaseTab: "storage", databaseRelation: "public.assets" },
    );
    expect(
      await screen.findByRole("tab", { name: "Storage", selected: true }),
    ).toBeInTheDocument();
    expect(await screen.findByText(/Native disk capacity and usage are not observed/)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Browse all tables" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Browse all indexes" }),
    ).toBeInTheDocument();
    expect(
      fetch.mock.calls.some(([input]) => input.includes("infrastructure")),
    ).toBe(false);
    expect(
      screen.getByRole("complementary", { name: "Selected database relation" }),
    ).toBeInTheDocument();
  });
  it("identifies session selections by PID and backend start rather than PID alone", async () => {
    wrap(
      <Screen name="database" />,
      "/database", { databaseTab: "activity", databaseSession: "pid-10-start-a" },
    );
    const inspector = await screen.findByRole("complementary", {
      name: "Selected database session",
    });
    expect(await within(inspector).findByText("reader")).toBeInTheDocument();
    expect(within(inspector).queryByText("writer")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /PID 10\s*idle/i }));
    expect(await within(inspector).findByText("writer")).toBeInTheDocument();
  });
  it("closes an in-memory database session with Escape and restores the activity tab", async () => {
    wrap(
      <Screen name="database" />,
      "/database", { databaseTab: "activity", databaseSession: "pid-10-start-a" },
    );
    const inspector = await screen.findByRole("complementary", {
      name: "Selected database session",
    });
    const heading = within(inspector).getByRole("heading", {
      name: "Session evidence",
    });
    await waitFor(() => expect(heading).toHaveFocus());
    fireEvent.keyDown(heading, { key: "Escape" });
    await waitFor(() =>
      expect(
        screen.queryByRole("complementary", {
          name: "Selected database session",
        }),
      ).not.toBeInTheDocument(),
    );
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: "Activity" })).toHaveFocus(),
    );
  });
  it("shows capability gaps instead of healthy zero for unsupported advanced views", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) =>
        input === "/api/v1/database"
          ? json(
              observation(
                {
                  database: "aggro",
                  logicalBytes: 12,
                  capabilities: { status: "unsupported" },
                  maintenance: {
                    status: "unsupported",
                    databaseXidAge: null,
                    autovacuumFreezeMaxAge: null,
                    tables: [],
                    vacuumProgress: [],
                    analyzeProgress: [],
                  },
                },
                "partial",
              ),
            )
          : fetcher(input),
      ),
    );
    wrap(<Screen name="database" />, "/database", { databaseTab: "maintenance" });
    expect(
      await screen.findByText(/Maintenance diagnostics are unsupported/),
    ).toBeInTheDocument();
    expect(
      screen.getByText("DATABASE XID AGE").closest("article"),
    ).toHaveTextContent("Unknown");
    expect(
      screen.queryByRole("heading", { name: "Vacuum progress" }),
    ).not.toBeInTheDocument();
  });
  it("supports keyboard tab selection without changing the URL", async () => {
    wrap(<Screen name="database" />, "/database");
    const overview = await screen.findByRole("tab", { name: "Overview" });
    fireEvent.keyDown(overview, { key: "ArrowRight" });
    expect(
      screen.getByRole("tab", { name: "Activity", selected: true }),
    ).toHaveFocus();
    expect(
      await screen.findByRole("heading", { name: "Sessions" }),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Current URL")).toHaveTextContent("/database");
    fireEvent.click(screen.getByRole("tab", { name: "Overview" }));
    expect(screen.getByRole("tab", { name: "Overview", selected: true })).toBeInTheDocument();
  });
});
describe("real retained history", () => {
  it("breaks a counter trend when statistics reset even if the new counter is higher", () => {
    const result = chartPoints(
      [
        {
          sampledAt: "2026-10-19T01:00:00Z",
          data: { transactionsCommitted: 10, statsResetAt: "a" },
        },
        {
          sampledAt: "2026-10-19T01:01:00Z",
          data: { transactionsCommitted: 20, statsResetAt: "b" },
        },
      ],
      "transactionsCommitted",
    );
    expect(result.some((point) => point.state === "Counter reset")).toBe(true);
  });
  it("selects exact stage history rather than global counters", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        json({
          points: [
            {
              sampledAt: new Date().toISOString(),
              data: {
                stages: { "stage:catalog": { policies: null, ready: null } },
                ready: 999,
              },
            },
          ],
        }),
      ),
    );
    wrap(
      <History
        defaultEntity="pipeline"
        allowedEntities={["pipeline"]}
        stageId="stage:catalog"
      />,
      "/indexers", { historyMetric: "ready" },
    );
    expect(
      await screen.findByText(/No valid samples for this metric/),
    ).toBeInTheDocument();
    expect(screen.queryByText("999")).not.toBeInTheDocument();
  });
  it("leaves missing top-relation cohort members as unknown samples", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        json({
          points: [
            {
              sampledAt: new Date().toISOString(),
              data: { relations: [{ key: "other", bytes: 999 }] },
            },
          ],
        }),
      ),
    );
    wrap(
      <History
        defaultEntity="database"
        allowedEntities={["database"]}
        relationKey="public.assets"
      />,
      "/database", { databaseTab: "storage" },
    );
    expect(
      await screen.findByText(/No valid samples for this metric/),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Cohort membership changes remain gaps/),
    ).toBeInTheDocument();
  });
});

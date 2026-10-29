import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ResponseFor } from "./api";
import { RuntimeEvidence } from "./RuntimeEvidence";

type Runtime = ResponseFor<"/api/v1/runtime">;
afterEach(() => vi.restoreAllMocks());
function fixture(): Runtime {
  const source = (data: Record<string, unknown> | null, status: Runtime["sources"][string]["status"] = "ok") => ({ source: "local-fixture", status, sampledAt: status === "unavailable" ? null : new Date().toISOString(), checkedAt: new Date().toISOString(), reason: status === "unavailable" ? "Read permission is unavailable" : "", data });
  return {
    schemaVersion: 1, platform: "cloud-run", readOnly: true,
    sources: {
      cloudRun: source({ resources: [{ name: "aggro-api", state: "ready", latestReadyRevision: "aggro-api-0002-abc", maxInstances: 8, minInstances: 0 }] }),
      cloudSQL: source(null, "unavailable"),
      cloudMetrics: source({ items: [{ resource: "aggro-api", metric: "instances", state: "idle", value: 0, observedAt: new Date().toISOString() }], coverage: "Absent series are unknown" }, "stale"),
      archive: source({ pending: { pendingObserved: 1, truncated: false }, batches: [{ network: "mainnet", state: "failed", failure_code: "archive_operation_failed" }], coverage: "Latest 20 batches" }, "partial"),
      workers: source({ items: [{ network: "mainnet", state: "stale", observedAt: "2026-01-01T00:00:00Z", data: { ready: false, cpuPercent: null, sourceLeaseLive: false } }] }, "stale"),
      capacity: source({ items: [{ observed_at: new Date().toISOString(), action: "refuse", status: "capped", reason: "forecast_cost_cap", current_workers: 1, desired_workers: 2, worker_max: 2, sql_storage_cap_gib: 500, forecast_usd_micros: null, evidence_gaps: ["cost_evidence_stale"] }] }),
      provider: source({ items: [{ provider: "ogmios", billing_known: false, active_sessions: 0, blocked_expired_sessions: 1 }] }),
    },
  };
}
function show(view: "infrastructure" | "database" | "indexers" | "sources", collect = vi.fn(), collecting = false) {
  return render(<MemoryRouter><RuntimeEvidence data={fixture()} view={view} collect={collect} collecting={collecting} /></MemoryRouter>);
}
describe("managed runtime evidence", () => {
  it("requires an explicit owner action for platform collection", () => {
    const collect = vi.fn(); show("infrastructure", collect);
    expect(collect).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Collect platform evidence" }));
    expect(collect).toHaveBeenCalledOnce();
    for (const name of ["Resize", "Deploy", "Sign", "Arm controller"]) expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
  });
  it("preserves native unknown, stale values and real zero independently", () => {
    show("sources");
    const sql = screen.getByRole("region", { name: "Cloud SQL configuration" });
    expect(sql).toHaveTextContent("Read permission is unavailable");
    expect(sql).toHaveTextContent("No sample");
    expect(sql).toHaveTextContent("Values remain unknown");
    const metrics = screen.getByRole("region", { name: "Native instance & disk samples" });
    expect(metrics).toHaveTextContent("Stale");
    expect(within(metrics).getByText("0")).toBeInTheDocument();
    expect(metrics).toHaveTextContent("not been verified as current");
  });
  it("shows archive failure, stale workers, capacity refusal and billing gaps", () => {
    show("indexers");
    expect(screen.getByRole("region", { name: "Evidence archive" })).toHaveTextContent("archive_operation_failed");
    expect(screen.getByRole("region", { name: "Capacity decisions & limits" })).toHaveTextContent("forecast_cost_cap");
    expect(screen.getByRole("region", { name: "Capacity decisions & limits" })).toHaveTextContent("can be exceeded by Cloud SQL critical maintenance");
    expect(screen.getByRole("region", { name: "Continuous workers" })).toHaveTextContent("Stale");
    expect(screen.getByText(/Billing coefficients and periods remain unknown/)).toBeInTheDocument();
  });
  it("describes native SQL storage as a maintenance-overridable guardrail", () => {
    const data = fixture();
    data.sources.cloudSQL = { ...data.sources.cloudSQL, status: "ok", data: { storageAutoResizeLimitGiB: "500", diskSizeGiB: "501" } };
    render(<MemoryRouter><RuntimeEvidence data={data} view="database" collect={vi.fn()} /></MemoryRouter>);
    const sql = screen.getByRole("region", { name: "Cloud SQL configuration" });
    expect(sql).toHaveTextContent("critical maintenance can exceed");
    expect(sql).toHaveTextContent("not storage or billing ceilings");
    expect(sql).toHaveTextContent("501");
  });
  it("announces bounded collection and disables repeated clicks", () => {
    show("infrastructure", vi.fn(), true);
    expect(screen.getByRole("button", { name: "Collecting native evidence…" })).toBeDisabled();
    expect(within(screen.getByRole("region", { name: "Managed runtime evidence" })).getByRole("status")).toHaveTextContent("Reading bounded native sources");
  });
});


describe("reported native recovery duration", () => {
  const at = "2030-01-08T12:00:00Z";
  function recovery(earliest: unknown, latest: unknown, status: Runtime["sources"][string]["status"] = "ok", sampledAt: string | null = at) {
    vi.spyOn(Date, "now").mockReturnValue(Date.parse(at));
    const data = fixture();
    data.sources.cloudRecovery = { source: "native-recovery-fixture", status, sampledAt, checkedAt: at, reason: "", data: { earliestRecoveryAt: earliest, latestRecoveryAt: latest, restoreVerified: true } };
    render(<MemoryRouter><RuntimeEvidence data={data} view="database" collect={vi.fn()} /></MemoryRouter>);
    return screen.getByRole("region", { name: "Recovery window" });
  }
  it.each([
    ["2030-01-01T11:59:00Z", "2030-01-08T11:59:00Z", "At least 7 days", "7d 0h 0m 0s"],
    ["2030-01-01T11:59:00.000000001Z", "2030-01-08T11:59:00Z", "Below 7 days", "6d 23h 59m 59s"],
    ["2030-01-08T11:59:00Z", "2030-01-08T11:59:00Z", "Below 7 days", "0d 0h 0m 0s"],
  ])("compares reported endpoints without rounding up or asserting restore: %s", (earliest, latest, comparison, duration) => {
    const panel = recovery(earliest, latest);
    expect(panel).toHaveTextContent(comparison);
    expect(panel).toHaveTextContent(duration);
    expect(panel).toHaveTextContent("Restore verification remains unknown");
    expect(within(panel).queryByText("Yes", { exact: true })).not.toBeInTheDocument();
  });
  it.each([
    [null, "2030-01-08T11:59:00Z", at],
    ["not-a-date", "2030-01-08T11:59:00Z", at],
    ["2029-02-30T00:00:00Z", "2029-03-01T00:00:00Z", at],
    ["2030-01-08T11:59:00Z", "2030-01-01T11:59:00Z", at],
    ["2030-01-01T11:59:00Z", "2030-01-08T12:00:01Z", at],
    ["2030-01-01T11:59:00Z", "2030-01-08T11:59:00Z", null],
    ["2030-01-01T11:59:00Z", "2030-01-08T11:59:00Z", "2030-01-08T12:00:01Z"],
  ])("keeps invalid, missing or future observations unknown: %s", (earliest, latest, sampledAt) => {
    const panel = recovery(earliest, latest, "ok", sampledAt);
    expect(panel).toHaveTextContent("reported duration remains unknown");
    expect(panel).not.toHaveTextContent("At least 7 days of reported duration");
    expect(panel).not.toHaveTextContent("Below 7 days of reported duration");
  });
  it("does not qualify stale or partial evidence even with a seven-day interval", () => {
    const panel = recovery("2030-01-01T11:50:00Z", "2030-01-08T11:50:00Z", "ok", "2030-01-08T11:54:59Z");
    expect(panel).toHaveTextContent("Recovery evidence is stale");
    expect(panel).not.toHaveTextContent("At least 7 days of reported duration");
  });
  it("keeps incomplete source evidence unknown", () => {
    const panel = recovery("2030-01-01T11:59:00Z", "2030-01-08T11:59:00Z", "partial");
    expect(panel).toHaveTextContent("reported duration remains unknown");
  });
  it.each(["database", "sources"] as const)("updates a mounted %s recovery panel through missing, returned and missing latest timestamps", (view) => {
    const now = "2030-01-08T12:02:00Z";
    const earliest = "2030-01-01T12:00:00.000000001Z";
    const latest = "2030-01-08T12:00:00Z";
    vi.spyOn(Date, "now").mockReturnValue(Date.parse(now));
    function observation(status: Runtime["sources"][string]["status"], returnedLatest: string | null, sampledAt: string): Runtime {
      const data = fixture();
      data.sources.cloudRecovery = { source: "native-recovery-fixture", status, sampledAt, checkedAt: now, reason: "", data: { earliestRecoveryAt: earliest, latestRecoveryAt: returnedLatest, restoreVerified: null } };
      return data;
    }
    const initial = observation("partial", null, "2030-01-08T12:00:00.000000005Z");
    const returned = observation("ok", latest, "2030-01-08T12:01:00.000000007Z");
    const missingAgain = observation("partial", null, "2030-01-08T12:01:30.000000009Z");
    const content = (data: Runtime) => <MemoryRouter><RuntimeEvidence data={data} view={view} collect={vi.fn()} /></MemoryRouter>;
    const mounted = render(content(initial));
    const panel = screen.getByRole("region", { name: "Recovery window" });
    const value = (label: string) => within(panel).getByText(label, { selector: "dt" }).nextElementSibling;
    expect(value("Latest Recovery At")).toHaveTextContent("Unknown");
    expect(value("Reported Duration")).toHaveTextContent("Unknown");
    expect(value("Duration Comparison")).toHaveTextContent("Unknown");
    expect(panel).toHaveTextContent("reported duration remains unknown");
    expect(within(panel).getByText("Observed 2m ago")).toBeInTheDocument();
    expect(value("Earliest Recovery At")?.querySelector("time")).toHaveAttribute("dateTime", "2030-01-01T12:00:00.000Z");

    mounted.rerender(content(returned));
    expect(screen.getByRole("region", { name: "Recovery window" })).toBe(panel);
    expect(value("Latest Recovery At")?.querySelector("time")).toHaveAttribute("dateTime", "2030-01-08T12:00:00.000Z");
    expect(value("Reported Duration")).toHaveTextContent("6d 23h 59m 59s");
    expect(value("Duration Comparison")).toHaveTextContent("Below 7 days of reported duration");
    expect(within(panel).getByText("Observed 1m ago")).toBeInTheDocument();
    expect(panel).not.toHaveTextContent("At least 7 days of reported duration");
    expect(panel).toHaveTextContent("does not prove continuous recoverability");
    expect(value("Restore Verified")).toHaveTextContent("Unknown");

    mounted.rerender(content(missingAgain));
    expect(screen.getByRole("region", { name: "Recovery window" })).toBe(panel);
    expect(value("Latest Recovery At")).toHaveTextContent("Unknown");
    expect(value("Reported Duration")).toHaveTextContent("Unknown");
    expect(value("Duration Comparison")).toHaveTextContent("Unknown");
    expect(value("Restore Verified")).toHaveTextContent("Unknown");
    expect(panel).toHaveTextContent("reported duration remains unknown");
    expect(panel).not.toHaveTextContent("Below 7 days of reported duration");
    expect(within(panel).getByText("Observed 30s ago")).toBeInTheDocument();
    expect(within(panel).queryByText("Yes", { exact: true })).not.toBeInTheDocument();
    expect(initial.sources.cloudRecovery.sampledAt).toBe("2030-01-08T12:00:00.000000005Z");
    expect(returned.sources.cloudRecovery.data?.earliestRecoveryAt).toBe(earliest);
    expect(missingAgain.sources.cloudRecovery.data?.latestRecoveryAt).toBeNull();
  });
});


it("shows a safe reason for an unavailable Run resource alongside observed resources", () => {
  const data = fixture();
  data.sources.cloudRun = { ...data.sources.cloudRun, status: "partial", data: { resources: [{ name: "api", kind: "service", state: "ready" }, { name: "worker", kind: "worker pool", state: "unavailable", reason: "Native platform billing is disabled" }] } };
  render(<MemoryRouter><RuntimeEvidence data={data} view="infrastructure" collect={vi.fn()} /></MemoryRouter>);
  const table = screen.getByRole("table", { name: "Configured Cloud Run resources" });
  expect(table).toHaveTextContent("Native platform billing is disabled");
  expect(table).toHaveTextContent("ready");
});

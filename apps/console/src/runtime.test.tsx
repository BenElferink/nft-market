import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { describe, expect, it, vi } from "vitest";
import type { ResponseFor } from "./api";
import { RuntimeEvidence } from "./RuntimeEvidence";

type Runtime = ResponseFor<"/api/v1/runtime">;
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

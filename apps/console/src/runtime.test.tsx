import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ResponseFor } from "./api";
import { RuntimeEvidence } from "./RuntimeEvidence";

type Runtime = ResponseFor<"/api/v1/runtime">;
afterEach(() => vi.restoreAllMocks());
function fixture(): Runtime {
  const source = (data: Record<string, unknown> | null, status: Runtime["sources"][string]["status"] = "ok") => ({ source: "local-fixture", status, sampledAt: status === "unavailable" ? null : new Date().toISOString(), checkedAt: new Date().toISOString(), reason: status === "unavailable" ? "Read permission is unavailable" : "", data });
  return {
    schemaVersion: 1, platform: "render", readOnly: true,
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
describe("Render runtime evidence", () => {
  function renderFixture(): Runtime {
    const data = fixture();
    data.platform = "render";
    data.sources.activation = { source: "console-process-configuration", status: "partial", sampledAt: null, checkedAt: new Date().toISOString(), reason: "Other services have not been observed", data: { consoleMarketIsLive: false, operatorActivationAvailable: false, apiMarketIsLive: null, brokerMarketIsLive: null, authorizerMarketIsLive: null } };
    for (const key of ["renderPlatform", "renderRecovery"]) data.sources[key] = { source: "render-native", status: "unavailable", sampledAt: null, checkedAt: new Date().toISOString(), reason: "Native evidence has not been observed", data: null };
    return data;
  }
  it("shows default-off console configuration without claiming other services are disabled", () => {
    const collect = vi.fn();
    render(<MemoryRouter><RuntimeEvidence data={renderFixture()} view="sources" /></MemoryRouter>);
    const activation = screen.getByRole("region", { name: "Trading activation boundary" });
    expect(activation).toHaveTextContent("Disabled");
    expect(activation).toHaveTextContent("Unavailable in this console");
    expect(activation).toHaveTextContent("does not prove the deployed API");
    expect(within(activation).getAllByText("Unknown")).toHaveLength(3);
    expect(screen.queryByRole("button", { name: /Collect/ })).not.toBeInTheDocument();
    expect(screen.queryByText("Reading bounded native sources…")).not.toBeInTheDocument();
    expect(collect).not.toHaveBeenCalled();
  });
  it("keeps native recovery unknown and excludes historical Google success", () => {
    render(<MemoryRouter><RuntimeEvidence data={renderFixture()} view="sources" /></MemoryRouter>);
    expect(screen.getByRole("region", { name: "Render recovery evidence" })).toHaveTextContent("Values remain unknown");
    expect(screen.queryByRole("region", { name: "Cloud Run revisions" })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Capacity decisions & limits" })).not.toBeInTheDocument();
    expect(screen.queryByText("aggro-api-0002-abc")).not.toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Broker process samples" })).toHaveTextContent("Stale");
  });
  it("retains query failure and unknown activation states", () => {
    const data = renderFixture();
    data.sources.activation.data = null;
    render(<MemoryRouter><RuntimeEvidence data={data} view="infrastructure" error="Console is unavailable" /></MemoryRouter>);
    expect(screen.getByRole("alert")).toHaveTextContent("Console is unavailable");
    expect(screen.getByRole("region", { name: "Trading activation boundary" })).toHaveTextContent("Values remain unknown");
  });
});

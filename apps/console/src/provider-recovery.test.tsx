import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { describe, expect, it, vi } from "vitest";
import type { ResponseFor } from "./api";
import { RuntimeEvidence } from "./RuntimeEvidence";

type Runtime = ResponseFor<"/api/v1/runtime">;
const at = "2026-10-27T14:00:00Z";
function recoveryData() {
  return {
    schemaVersion: 1, scope: "latest-100-episodes", empty: false,
    episodeLimit: 100, episodeDetailsLimit: 20, attemptLimit: 5, truncated: true,
    summary: [{ network: "mainnet", provider: "ogmios", openEpisodes: 1, connecting: 0, retrying: 1, escalated: 1, resolved: 1, attempts: "9007199254740993", owner: "private-sentinel" }],
    episodes: [
      { id: "9007199254740993", network: "mainnet", provider: "ogmios", state: "escalated", attempts: "9", lastFailureCode: "throttled", nextRetryAt: "2026-10-27T14:05:00Z", escalatedAt: at, resolvedAt: null, createdAt: at, updatedAt: at, attemptsTruncated: true, token: "private-sentinel", recentAttempts: [{ startedAt: at, finishedAt: at, outcomes: ["throttled"] }] },
      { id: "2", network: "mainnet", provider: "ogmios", state: "resolved", attempts: "1", lastFailureCode: null, nextRetryAt: null, escalatedAt: null, resolvedAt: at, createdAt: at, updatedAt: at, attemptsTruncated: false, recentAttempts: [{ startedAt: at, finishedAt: at, outcomes: ["ready"] }] },
    ],
    providerDeferredJobs: { observed: 0, limit: 100, truncated: false, nextRetryAt: null },
    physicalClosureProved: false, billingKnown: false,
  };
}
function fixture(status: Runtime["sources"][string]["status"] = "partial"): Runtime {
  return { schemaVersion: 1, platform: "legacy", readOnly: true, sources: {
    providerRecovery: { source: "postgresql-provider-recovery", status, sampledAt: at, checkedAt: at, reason: "Recovery needs attention; bounded automatic retries continue", data: recoveryData() },
  } };
}
function show(data = fixture(), view: "indexers" | "sources" = "indexers") {
  render(<MemoryRouter><RuntimeEvidence data={data} view={view} collect={vi.fn()} /></MemoryRouter>);
  return screen.getByRole("region", { name: "Automatic Ogmios recovery" });
}
describe("collector-backed automatic recovery evidence", () => {
  it.each(["indexers", "sources"] as const)("shows retry, escalation, resolution and exact decimal counters in %s", (view) => {
    const panel = show(fixture(), view);
    expect(panel).toHaveTextContent("Partial");
    expect(panel).toHaveTextContent("bounded automatic retries continue");
    expect(panel).toHaveTextContent("counts overlap");
    expect(panel).toHaveTextContent("including jobs currently locked by a worker");
    expect(panel).toHaveTextContent("This sample is truncated");
    const summary = within(panel).getByRole("table", { name: "Sampled Ogmios recovery summary" });
    expect(summary).toHaveTextContent("9007199254740993");
    const episodes = within(panel).getByRole("table", { name: "Automatic recovery episodes" });
    for (const value of ["escalated", "resolved", "throttled", "2026-10-27T14:05:00Z"]) expect(episodes).toHaveTextContent(value);
    fireEvent.click(within(panel).getByText("Recent connection attempts", { exact: true }));
    expect(within(panel).getByRole("table", { name: "Recent automatic recovery attempts" })).toHaveTextContent("ready");
    expect(panel).not.toHaveTextContent("private-sentinel");
    expect(panel).toHaveTextContent("Those claims remain unproved");
    for (const name of [/release/i, /reset/i, /retry now/i]) expect(within(panel).queryByRole("button", { name })).not.toBeInTheDocument();
  });
  it("keeps a known empty sample and observed zero separate from unavailable evidence", () => {
    const data = fixture("ok");
    data.sources.providerRecovery.data = { ...recoveryData(), empty: true, truncated: false, summary: [], episodes: [] };
    const panel = show(data);
    expect(panel).toHaveTextContent("No retained recovery episodes were observed");
    expect(panel).toHaveTextContent("does not establish provider health");
    expect(within(panel).getByText("0", { exact: true })).toBeInTheDocument();
    expect(panel).not.toHaveTextContent("Values remain unknown");
  });
  it.each(["The safe recovery observation contract is not configured", "The collector cannot read the safe recovery observation"])("preserves unavailable evidence: %s", (reason) => {
    const data = fixture("unavailable");
    data.sources.providerRecovery = { ...data.sources.providerRecovery, data: null, sampledAt: null, reason };
    const panel = show(data);
    expect(panel).toHaveTextContent(reason);
    expect(panel).toHaveTextContent("No sample");
    expect(panel).toHaveTextContent("Values remain unknown");
    expect(within(panel).queryByRole("table")).not.toBeInTheDocument();
  });
  it("retains stale history and its original sample clock", () => {
    const panel = show(fixture("stale"));
    expect(panel).toHaveTextContent("Historical values below have not been verified as current");
    expect(within(panel).getByText(/^Observed \d/)).toHaveAttribute("title", new Date(at).toLocaleString());
    expect(panel).toHaveTextContent("throttled");
  });
  it("shows deferred jobs even when no episodes are retained", () => {
    const data = fixture();
    data.sources.providerRecovery.data = { ...recoveryData(), empty: true, truncated: false, summary: [], episodes: [], providerDeferredJobs: { observed: 3, limit: 100, truncated: false, nextRetryAt: "2026-10-27T14:01:00Z" } };
    const panel = show(data);
    expect(panel).toHaveTextContent("2026-10-27T14:01:00Z");
    expect(panel).toHaveTextContent("deterministic failure retry budget");
    expect(panel).toHaveTextContent("does not prove a worker is running");
  });
  it("shows unknown for old payloads and rejects malformed data without fabricating zero", () => {
    const data = fixture();
    data.sources.providerRecovery.data = { schemaVersion: 2, secret: "private-sentinel" };
    const panel = show(data);
    expect(panel).toHaveTextContent("Counts and retry deadlines remain unknown");
    expect(panel).not.toHaveTextContent("private-sentinel");
  });
  it("keeps an explicit unknown pane when an older runtime omits the source", () => {
    const data = fixture();
    delete data.sources.providerRecovery;
    expect(show(data)).toHaveTextContent("Recovery evidence has not been collected");
  });
});

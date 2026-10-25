import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { queryClient } from "./api";
import { Screen, workloadTotals } from "./screens";

function show(name: "infrastructure" | "sources", data: Record<string, unknown>, platform?: "legacy" | "cloud-run") {
  queryClient.clear();
  vi.stubGlobal("fetch", vi.fn(async (input: string | URL | Request) => new Response(JSON.stringify(String(input).startsWith("/api/v1/runtime") ? { schemaVersion: 1, readOnly: true, platform, sources: {} } : { source: "replica-fixture", status: "ok", sampledAt: new Date().toISOString(), data }), { status: 200, headers: { "Content-Type": "application/json" } })));
  return render(<QueryClientProvider client={queryClient}><MemoryRouter><Screen name={name} /></MemoryRouter></QueryClientProvider>);
}
afterEach(() => { cleanup(); queryClient.clear(); vi.unstubAllGlobals(); });
describe("controller and Pooler owner evidence", () => {
  it("separates desired counts, native observed zero and pending generations", async () => {
    show("infrastructure", { workloads: [{ namespace: "public", kind: "Deployment", name: "api", uid: "api-uid", desiredReplicas: 1, observedReplicas: 0, readyReplicas: 0, updatedReplicas: 0, generation: 3, observedGeneration: 2, generationCurrent: false, pods: 0, ready: 0 }], pods: [], poolersStatus: "ok", poolers: [{ namespace: "postgres", name: "aggro-pooler", cluster: "aggro-pg", uid: "pooler-uid", generation: 3, desiredInstances: 1 }] }, "legacy");
    const workload = await screen.findByRole("table", { name: "public workloads" });
    expect(within(workload).getByRole("columnheader", { name: "Desired Replicas" })).toBeInTheDocument();
    expect(within(workload).getByRole("columnheader", { name: "Observed Replicas" })).toBeInTheDocument();
    expect(within(workload).getByRole("cell", { name: "No" })).toBeInTheDocument();
    expect(within(workload).getAllByRole("cell", { name: "0" }).length).toBeGreaterThan(1);
    const poolers = screen.getByRole("table", { name: "CNPG pooler owner configuration" });
    expect(within(poolers).getByRole("columnheader", { name: "Desired Instances" })).toBeInTheDocument();
    expect(within(poolers).queryByRole("columnheader", { name: /ready/i })).not.toBeInTheDocument();
    expect(screen.getByText(/names alone do not establish their relationship/)).toBeInTheDocument();
    expect(workloadTotals({ pods: [], poolers: [{ cpuCores: 999, memoryBytes: 999 }] }).cpuCores).toBe(0);
  });
  it("renders missing legacy controller fields and unavailable Pooler data as unknown", async () => {
    show("infrastructure", { workloads: [{ namespace: "public", kind: "Deployment", name: "legacy", pods: 0, ready: 0 }], pods: [] }, "legacy");
    const table = await screen.findByRole("table", { name: "public workloads" });
    expect(within(table).getAllByRole("cell", { name: "Unknown" })).toHaveLength(8);
    expect(within(screen.getByRole("region", { name: "CNPG pooler owner evidence" })).getByText("Collection unavailable in this sample.")).toBeInTheDocument();
  });
  it.each(["legacy", "cloud-run"] as const)("keeps Sources collection wording within the selected runtime: %s", async (platform) => {
    show("sources", { sources: [] }, platform);
    const boundary = await screen.findByRole("region", { name: "Collection boundary" });
    if (platform === "cloud-run") {
      expect(boundary).toHaveTextContent("Owner collection → fixed native Cloud Run / Cloud SQL evidence");
      expect(boundary).not.toHaveTextContent("local Kubernetes");
    } else {
      expect(boundary).toHaveTextContent("Collector → local Kubernetes / PostgreSQL");
      expect(boundary).toHaveTextContent("Provider admission → stored SQL evidence");
      expect(boundary).not.toHaveTextContent("Ogmios");
      expect(boundary).not.toHaveTextContent("fixed native Cloud Run");
    }
  });
});

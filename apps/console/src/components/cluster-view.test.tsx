import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ClusterView } from "@/components/cluster-view";
import type { ClusterSnapshot } from "@/lib/types";

vi.mock("next/dynamic", () => ({
  default: () =>
    function ChartsStub() {
      return <p>Charts</p>;
    },
}));

function cluster(overrides: Partial<ClusterSnapshot> = {}): ClusterSnapshot {
  return {
    sampledAt: "2026-06-15T12:00:00.000Z",
    coverage: { metrics: "unavailable", monitoring: "ok", tip: "ok" },
    totals: { cpuMillis: null, memoryBytes: null, cpuRequestMillis: 1000, memoryRequestBytes: null },
    disk: { postgres: { logicalBytes: 10, pvcCapacityBytes: 100, volumeUsedBytes: 40, coverage: "partial" } },
    namespaces: [
      {
        name: "aggro",
        cpuMillis: null,
        memoryBytes: 2048,
        deployments: [
          {
            name: "api",
            replicas: 2,
            ready: 1,
            cpuMillis: 0,
            memoryBytes: 2048,
            cpuRequestMillis: 500,
            memoryRequestBytes: 4096,
            pods: [
              {
                name: "api-0",
                cpuMillis: null,
                memoryBytes: 1024,
                cpuRequestMillis: 500,
                memoryRequestBytes: null,
                ready: true,
              },
            ],
          },
        ],
      },
    ],
    omitted: 0,
    ...overrides,
  };
}

describe("cluster view", () => {
  it("stacks namespace, deployment, and pod without treating missing CPU as zero", () => {
    render(<ClusterView cluster={cluster()} now={Date.parse("2026-06-15T12:00:10.000Z")} />);
    const text = document.body.textContent ?? "";
    expect(text.indexOf("Namespace aggro")).toBeLessThan(text.indexOf("Deployment api"));
    expect(text.indexOf("Deployment api")).toBeLessThan(text.indexOf("Pod api-0"));
    expect(screen.queryByRole("table")).toBeNull();
    const totals = screen.getByRole("region", { name: "Cluster totals" });
    expect(totals).toHaveTextContent("Unknown");
    expect(totals).not.toHaveTextContent("0%");
    expect(screen.getByRole("region", { name: "Postgres disk" })).toHaveTextContent("Volume usage percent is withheld");
    expect(screen.getByRole("region", { name: "Postgres disk" })).not.toHaveTextContent("40%");
    expect(screen.getByText("Metrics: Unavailable")).toBeInTheDocument();
  });

  it("does not present handler-zeroed usage as a measurement when metrics are unavailable", () => {
    render(
      <ClusterView
        cluster={cluster({
          totals: { cpuMillis: 0, memoryBytes: 0, cpuRequestMillis: 1000, memoryRequestBytes: 2048 },
          namespaces: [
            {
              name: "aggro",
              cpuMillis: 0,
              memoryBytes: 0,
              deployments: [
                {
                  name: "api",
                  replicas: 1,
                  ready: 1,
                  cpuMillis: 0,
                  memoryBytes: 0,
                  cpuRequestMillis: 500,
                  memoryRequestBytes: 4096,
                  pods: [
                    {
                      name: "api-0",
                      cpuMillis: 0,
                      memoryBytes: 0,
                      cpuRequestMillis: 500,
                      memoryRequestBytes: 1024,
                      ready: true,
                    },
                  ],
                },
              ],
            },
          ],
        })}
        now={Date.parse("2026-06-15T12:00:10.000Z")}
      />,
    );
    const totals = screen.getByRole("region", { name: "Cluster totals" });
    expect(totals).toHaveTextContent("Unknown used");
    expect(totals).not.toHaveTextContent("0 m used");
    expect(totals).not.toHaveTextContent("0 B used");
    expect(totals).not.toHaveTextContent("0%");
    expect(screen.getByRole("region", { name: "Namespace aggro" }).querySelector("dl")?.textContent).toBe(
      "CPUUnknownMemoryUnknown",
    );
    expect(screen.getByRole("progressbar", { name: "api CPU" })).toHaveAttribute(
      "aria-valuetext",
      expect.stringContaining("Unknown used"),
    );
    expect(screen.getByRole("progressbar", { name: "api-0 memory" })).toHaveAttribute(
      "aria-valuetext",
      expect.stringContaining("Unknown used"),
    );
    expect(screen.getByRole("progressbar", { name: "api CPU" })).not.toHaveAttribute(
      "aria-valuetext",
      expect.stringContaining("0 m used"),
    );
  });

  it("shows a real zero and a disk percent when coverage is ok", () => {
    render(
      <ClusterView
        cluster={cluster({
          coverage: { metrics: "ok", monitoring: "ok", tip: "ok" },
          totals: { cpuMillis: 0, memoryBytes: 0, cpuRequestMillis: 1000, memoryRequestBytes: 2048 },
          disk: { postgres: { logicalBytes: 50, pvcCapacityBytes: 100, volumeUsedBytes: 25, coverage: "ok" } },
        })}
        now={Date.parse("2026-06-15T12:00:10.000Z")}
      />,
    );
    expect(screen.getByRole("region", { name: "Cluster totals" })).toHaveTextContent("0%");
    expect(screen.getByRole("region", { name: "Postgres disk" })).toHaveTextContent("25% of PVC capacity");
  });

  it("marks an old sample as stale and an empty namespace list as empty", () => {
    render(
      <ClusterView
        cluster={cluster({ sampledAt: "2026-06-15T10:00:00.000Z", namespaces: [] })}
        now={Date.parse("2026-06-15T12:00:00.000Z")}
      />,
    );
    expect(screen.getByText(/\(stale\)/)).toBeInTheDocument();
    expect(screen.getByText("No namespaces reported.")).toBeInTheDocument();
  });
});

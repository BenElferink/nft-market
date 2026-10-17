import { describe, expect, it } from "vitest";
import { parseCluster, parseErrors, parseIndexers, parseSeries } from "@/lib/parse";

describe("API parsers", () => {
  it("keeps null metrics null and empty lists empty", () => {
    const cluster = parseCluster({
      sampledAt: null,
      coverage: { metrics: "unavailable", monitoring: "ok", tip: "partial" },
      totals: { cpuMillis: null, memoryBytes: 0, cpuRequestMillis: null, memoryRequestBytes: 1024 },
      disk: { postgres: { logicalBytes: null, pvcCapacityBytes: 10, volumeUsedBytes: null, coverage: "partial" } },
      namespaces: [],
    });
    expect(cluster.totals.cpuMillis).toBeNull();
    expect(cluster.totals.memoryBytes).toBe(0);
    expect(cluster.disk.postgres.volumeUsedBytes).toBeNull();
    expect(cluster.namespaces).toEqual([]);
    expect(cluster.coverage.metrics).toBe("unavailable");
  });

  it("marks a missing namespace list as unavailable", () => {
    expect(parseCluster({ coverage: {}, totals: {}, disk: {}, namespaces: null }).namespaces).toBeNull();
  });

  it("does not turn missing queue counts into zeros", () => {
    const indexers = parseIndexers({
      chain: { queues: { discover: {}, policy: null, asset: { ready: 0, leased: 1, delayed: 2, unfinished: 3 } } },
      market: { queues: {}, errors: {}, addresses: [] },
    });
    expect(indexers.chain?.queues.discover).toEqual({ ready: null, leased: null, delayed: null, unfinished: null });
    expect(indexers.chain?.queues.asset.ready).toBe(0);
    expect(indexers.market?.addresses).toEqual([]);
  });

  it("treats an unknown series source as unavailable", () => {
    expect(parseSeries({ range: "1h", source: "elsewhere", points: [{ t: "2026-06-15T12:00:00Z", cpuMillis: null, memoryBytes: null, diskUsedBytes: null }] })).toMatchObject({
      source: "unavailable",
      points: [{ cpuMillis: null, memoryBytes: null, diskUsedBytes: null }],
    });
  });

  it("distinguishes a missing error list from an empty one", () => {
    expect(parseErrors({ errors: null }).errors).toBeNull();
    expect(parseErrors({ errors: [] }).errors).toEqual([]);
  });
});

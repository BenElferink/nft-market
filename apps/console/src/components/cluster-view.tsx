"use client";

import dynamic from "next/dynamic";
import { Meter } from "@/components/meter";
import { OmittedNote, PollRegion } from "@/components/poll-region";
import { ResourceTree } from "@/components/resource-tree";
import { UsageBar } from "@/components/usage-bar";
import { useUnauthorized } from "@/components/unauthorized";
import { coverageLabel, diskLogicalRatio, diskUsedRatio, isCovered } from "@/lib/coverage";
import { formatBytes, formatCpu, formatPercent, formatTime } from "@/lib/format";
import { navigate } from "@/lib/navigate";
import { parseCluster, parseSeries } from "@/lib/parse";
import { usePolledGet } from "@/lib/poll";
import { consoleHref, seriesPath } from "@/lib/routes";
import { isStaleSample } from "@/lib/sample-age";
import type { ClusterSnapshot, SeriesRange } from "@/lib/types";
import type { SeriesChartsProps } from "@/components/series-charts";

const SeriesCharts = dynamic<SeriesChartsProps>(
  () => import("@/components/series-charts").then((mod) => mod.SeriesCharts),
  { ssr: false, loading: () => <p role="status">Loading charts…</p> },
);

const RANGES: SeriesRange[] = ["1h", "24h", "7d"];

function coveragePartial(cluster: ClusterSnapshot): boolean {
  return (
    !isCovered(cluster.coverage.metrics) ||
    !isCovered(cluster.coverage.monitoring) ||
    !isCovered(cluster.coverage.tip) ||
    !isCovered(cluster.disk.postgres.coverage)
  );
}

export function ClusterView({ cluster, now }: { cluster: ClusterSnapshot; now: number | null }) {
  const metricsCovered = isCovered(cluster.coverage.metrics);
  const disk = cluster.disk.postgres;
  const usedRatio = diskUsedRatio(disk);
  const logicalRatio = diskLogicalRatio(disk);
  return (
    <div className="stack">
      <p>
        Sampled {formatTime(cluster.sampledAt)}
        {now != null && isStaleSample(cluster.sampledAt, now) ? " (stale)" : ""}
      </p>
      <div className="chips" aria-label="Coverage">
        <span className={isCovered(cluster.coverage.metrics) ? "chip ok" : "chip warn"}>Metrics: {coverageLabel(cluster.coverage.metrics)}</span>
        <span className={isCovered(cluster.coverage.monitoring) ? "chip ok" : "chip warn"}>Monitoring: {coverageLabel(cluster.coverage.monitoring)}</span>
        <span className={isCovered(cluster.coverage.tip) ? "chip ok" : "chip warn"}>Tip: {coverageLabel(cluster.coverage.tip)}</span>
        <span className={isCovered(disk.coverage) ? "chip ok" : "chip warn"}>Disk: {coverageLabel(disk.coverage)}</span>
      </div>
      {coveragePartial(cluster) ? (
        <p className="banner warn" role="status">
          Some cluster data is partial or unavailable. Missing figures are shown as unknown, not zero.
        </p>
      ) : null}
      <OmittedNote count={cluster.omitted} />
      <div className="split">
        <section className="panel" aria-labelledby="cluster-totals">
          <h2 id="cluster-totals">Cluster totals</h2>
          <UsageBar label="Total CPU" used={cluster.totals.cpuMillis} request={cluster.totals.cpuRequestMillis} format={formatCpu} covered={metricsCovered} />
          <UsageBar label="Total memory" used={cluster.totals.memoryBytes} request={cluster.totals.memoryRequestBytes} format={formatBytes} covered={metricsCovered} />
        </section>
        <section className="panel" aria-labelledby="postgres-disk">
          <h2 id="postgres-disk">Postgres disk</h2>
          <dl className="kv">
            <dt>Logical size</dt>
            <dd>{formatBytes(disk.logicalBytes)}</dd>
            <dt>Volume used</dt>
            <dd>{formatBytes(disk.volumeUsedBytes)}</dd>
            <dt>PVC capacity</dt>
            <dd>{formatBytes(disk.pvcCapacityBytes)}</dd>
            <dt>Coverage</dt>
            <dd>{coverageLabel(disk.coverage)}</dd>
          </dl>
          {usedRatio == null ? (
            <p>Volume usage percent is withheld until disk coverage is OK and both volume bytes are present.</p>
          ) : (
            <Meter label="Volume used versus PVC" fraction={usedRatio} valueText={`${formatPercent(usedRatio)} of PVC capacity`} />
          )}
          {logicalRatio == null ? null : (
            <p>
              Logical size is {formatPercent(logicalRatio)} of PVC capacity ({formatBytes(disk.logicalBytes)} of {formatBytes(disk.pvcCapacityBytes)}).
            </p>
          )}
        </section>
      </div>
      <ResourceTree namespaces={cluster.namespaces} metricsCoverage={cluster.coverage.metrics} />
    </div>
  );
}

export function ClusterRoute({ range }: { range: SeriesRange }) {
  const onUnauthorized = useUnauthorized();
  const cluster = usePolledGet(true, "/api/cluster", parseCluster, onUnauthorized);
  const series = usePolledGet(true, seriesPath(range), parseSeries, onUnauthorized);

  return (
    <div className="stack">
      <fieldset className="seg">
        <legend>Chart range</legend>
        {RANGES.map((item) => (
          <label key={item}>
            <input
              type="radio"
              name="chart-range"
              value={item}
              checked={range === item}
              onChange={() => navigate(consoleHref("/", { range: item }))}
            />
            {item}
          </label>
        ))}
      </fieldset>
      <PollRegion snapshot={cluster} loadingLabel="Loading cluster…">
        {(data) => <ClusterView cluster={data} now={cluster.updatedAt} />}
      </PollRegion>
      <PollRegion snapshot={series} loadingLabel="Loading charts…">
        {(data) => <SeriesCharts series={data} selected={range} />}
      </PollRegion>
    </div>
  );
}

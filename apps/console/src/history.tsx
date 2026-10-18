import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
import {
  CartesianGrid,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { get } from "./api";
import { DataTable, Notice, Panel } from "./components";
import { age, format, label, numeric, record, rows } from "./format";

const metrics: Record<string, string[]> = {
  kubernetes: ["cpuCores", "memoryBytes", "pods", "readyPods", "restarts"],
  pipeline: [
    "historySlot",
    "historyAcceptedSlot",
    "historyCoveredSlot",
    "stableTargetSlot",
    "historyLagSlots",
    "chainLagSlots",
    "tipSlot",
    "chainSlot",
    "ready",
    "leased",
    "delayed",
    "exhausted",
    "waitingDatum",
    "activeWindows",
    "pendingItems",
    "unresolvedFailures",
  ],
  database: [
    "logicalBytes",
    "connections",
    "transactionsCommitted",
    "transactionsRolledBack",
    "blocksRead",
    "blocksHit",
    "deadlocks",
    "temporaryBytes",
  ],
  exporter: ["targets", "successfulTargets"],
  backups: ["total", "completed", "failed", "running"],
};
const counters = new Set([
  "transactionsCommitted",
  "transactionsRolledBack",
  "blocksRead",
  "blocksHit",
  "deadlocks",
  "temporaryBytes",
  "restarts",
]);
export function chartPoints(
  points: unknown,
  metric: string,
  expectedCadence?: number,
) {
  const samples = rows(points)
    .filter(
      (point) =>
        typeof point.sampledAt === "string" &&
        Number.isFinite(Date.parse(point.sampledAt)),
    )
    .sort(
      (a, b) =>
        Date.parse(String(a.sampledAt)) - Date.parse(String(b.sampledAt)),
    );
  const deltas = samples
    .slice(1)
    .map(
      (sample, i) =>
        Date.parse(String(sample.sampledAt)) -
        Date.parse(String(samples[i].sampledAt)),
    )
    .filter((delta) => delta > 0)
    .sort((a, b) => a - b);
  const cadence =
    expectedCadence ??
    (deltas.length ? deltas[Math.floor(deltas.length / 2)] : 15_000);
  const output: { sampledAt: string; value: number | null; state: string }[] =
    [];
  let previous: number | null = null;
  let previousAt: number | null = null;
  for (const sample of samples) {
    const at = Date.parse(String(sample.sampledAt));
    const value = numeric(record(sample.data)[metric]);
    if (
      previousAt !== null &&
      at - previousAt > Math.max(45_000, cadence * 2.5)
    )
      output.push({
        sampledAt: new Date(previousAt + 1).toISOString(),
        value: null,
        state: "Sample gap",
      });
    if (
      counters.has(metric) &&
      previous !== null &&
      value !== null &&
      value < previous
    )
      output.push({
        sampledAt: new Date(at - 1).toISOString(),
        value: null,
        state: "Counter reset",
      });
    output.push({
      sampledAt: String(sample.sampledAt),
      value,
      state: value === null ? "Unavailable" : "Observed",
    });
    previous = value;
    previousAt = at;
  }
  return output;
}
export function History({ defaultEntity }: { defaultEntity: string }) {
  const [params, setParams] = useSearchParams();
  const requestedEntity = params.get("historyEntity") ?? defaultEntity;
  const entity = Object.hasOwn(metrics, requestedEntity)
    ? requestedEntity
    : defaultEntity;
  const rawRange = params.get("range") ?? "1h";
  const range = ["1h", "24h", "7d"].includes(rawRange) ? rawRange : "1h";
  const requestedMetric = params.get("metric") ?? metrics[entity][0];
  const metric = metrics[entity].includes(requestedMetric)
    ? requestedMetric
    : metrics[entity][0];
  const query = useQuery({
    queryKey: ["history", entity, range],
    queryFn: ({ signal }) =>
      get("/api/v1/history", signal, new URLSearchParams({ entity, range })),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const response = record(query.data);
  const payload = record(response.data);
  const points = chartPoints(
    response.points ?? payload.points,
    metric,
    range === "7d" ? 900_000 : range === "24h" ? 180_000 : 60_000,
  );
  const observed = points.filter((point) => point.value !== null);
  const newest = points.at(-1);
  const previous = points.at(-2);
  const elapsed =
    newest && previous
      ? (Date.parse(newest.sampledAt) - Date.parse(previous.sampledAt)) / 1000
      : 0;
  const rate =
    /Slot$/.test(metric) &&
    !/Lag/.test(metric) &&
    newest?.value !== null &&
    newest?.value !== undefined &&
    previous?.value !== null &&
    previous?.value !== undefined &&
    elapsed > 0 &&
    newest.value >= previous.value
      ? (newest.value - previous.value) / elapsed
      : null;
  function update(key: string, value: string) {
    const next = new URLSearchParams(params);
    next.set(key, value);
    if (key === "historyEntity") next.delete("metric");
    setParams(next);
  }
  return (
    <Panel
      title="Resource pulse / local history"
      number="01"
      extra={<span className="chip">{range} · up to 720 samples</span>}
    >
      <div className="chart-controls">
        <label>
          Source
          <select
            value={entity}
            onChange={(event) => update("historyEntity", event.target.value)}
          >
            {Object.keys(metrics).map((key) => (
              <option key={key} value={key}>
                {label(key)}
              </option>
            ))}
          </select>
        </label>
        <label>
          Metric
          <select
            value={metric}
            onChange={(event) => update("metric", event.target.value)}
          >
            {metrics[entity].map((key) => (
              <option key={key} value={key}>
                {label(key)}
              </option>
            ))}
          </select>
        </label>
        <label>
          Range
          <select
            value={range}
            onChange={(event) => update("range", event.target.value)}
          >
            <option value="1h">1 hour</option>
            <option value="24h">24 hours</option>
            <option value="7d">7 days</option>
          </select>
        </label>
      </div>
      {query.isPending ? (
        <Notice>Loading bounded history…</Notice>
      ) : query.isError ? (
        <Notice alert>{query.error.message}</Notice>
      ) : !observed.length ? (
        <p className="empty">
          No valid samples for this metric and range. History begins when
          collection succeeds.
        </p>
      ) : (
        <>
          <div className="chart-summary">
            <strong>{label(metric)}</strong>
            <span>
              {observed.length} samples · last {age(observed.at(-1)?.sampledAt)}
            </span>
          </div>
          <div
            className="chart"
            role="img"
            aria-label={`${label(metric)} history. Gaps and counter resets break the line. A sample table follows.`}
          >
            <ResponsiveContainer width="100%" height={210} minWidth={1}>
              <LineChart
                data={points.map((point) => ({
                  ...point,
                  timestamp: Date.parse(point.sampledAt),
                }))}
                accessibilityLayer
                margin={{ top: 12, right: 10, bottom: 0, left: 0 }}
              >
                <CartesianGrid stroke="#23333b" vertical={false} />
                <XAxis
                  dataKey="timestamp"
                  type="number"
                  domain={[
                    query.dataUpdatedAt -
                      (range === "7d"
                        ? 604_800_000
                        : range === "24h"
                          ? 86_400_000
                          : 3_600_000),
                    query.dataUpdatedAt,
                  ]}
                  tickFormatter={(value) =>
                    new Date(value).toLocaleTimeString([], {
                      hour: "2-digit",
                      minute: "2-digit",
                    })
                  }
                  minTickGap={70}
                  stroke="#91a6ae"
                  fontSize={10}
                />
                <YAxis
                  width={65}
                  tickFormatter={(value) => format(value, metric)}
                  stroke="#91a6ae"
                  fontSize={10}
                />
                <Tooltip
                  contentStyle={{
                    background: "#101c23",
                    border: "1px solid #334852",
                    borderRadius: 6,
                    color: "#e1eceb",
                  }}
                  labelFormatter={(value) =>
                    new Date(Number(value)).toLocaleString()
                  }
                  formatter={(value) => [format(value, metric), label(metric)]}
                />
                <Line
                  dataKey="value"
                  type="linear"
                  stroke="#63e6b5"
                  strokeWidth={2}
                  connectNulls={false}
                  dot={{ r: 2.2, fill: "#63e6b5", strokeWidth: 0 }}
                  isAnimationActive={false}
                />
              </LineChart>
            </ResponsiveContainer>
          </div>
          <div className="chart-foot">
            <span>
              <b className="line-key" />
              Observed value
            </span>
            <span>Gaps & counter resets remain visible</span>
          </div>
        </>
      )}
      {rate !== null ? (
        <p className="note">
          Observed advance · {format(rate)} slots/s across {format(elapsed)}s
          between the latest valid samples.
        </p>
      ) : null}
      {points.length ? (
        <details className="chart-table">
          <summary>Accessible sample table ({points.length})</summary>
          <DataTable
            data={points.map((point) => ({
              sampledAt: point.sampledAt,
              [metric]: point.value,
              state: point.state,
            }))}
            name={`${label(metric)} history samples`}
          />
        </details>
      ) : null}
    </Panel>
  );
}

import { useQuery } from "@tanstack/react-query";
import { useViewState } from "./ViewState";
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
    "dormant",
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
    "tuplesReturned",
    "tuplesFetched",
    "tuplesInserted",
    "tuplesUpdated",
    "tuplesDeleted",
    "blocksReadMs",
    "blockWriteMs",
    "walRecords",
    "walBytes",
    "walWrites",
    "walSyncs",
    "archivedCount",
    "archiveFailedCount",
  ],
  databaseActivity: [
    "active",
    "idle",
    "idleInTransaction",
    "waiting",
    "blocked",
    "connections",
    "oldestTransactionAgeSeconds",
  ],
};
const counters = new Set([
  "transactionsCommitted",
  "transactionsRolledBack",
  "blocksRead",
  "blocksHit",
  "deadlocks",
  "temporaryBytes",
  "restarts",
  "tuplesReturned",
  "tuplesFetched",
  "tuplesInserted",
  "tuplesUpdated",
  "tuplesDeleted",
  "blocksReadMs",
  "blockWriteMs",
  "walRecords",
  "walBytes",
  "walWrites",
  "walSyncs",
  "archivedCount",
  "archiveFailedCount",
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
  let previousReset: unknown = undefined;
  for (const sample of samples) {
    const at = Date.parse(String(sample.sampledAt));
    const sampleData = record(sample.data);
    const value = numeric(sampleData[metric]);
    const reset =
      (metric === "walWrites" || metric === "walSyncs") &&
      "walIoStatsResetAt" in sampleData
        ? sampleData.walIoStatsResetAt
        : metric.startsWith("wal")
          ? (sampleData.walStatsResetAt ?? sampleData.statsResetAt)
          : metric.startsWith("archive")
            ? (sampleData.archiverStatsResetAt ?? sampleData.statsResetAt)
            : sampleData.statsResetAt;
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
      (value < previous ||
        (previousReset !== undefined &&
          reset !== undefined &&
          reset !== previousReset))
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
    previousReset = reset;
  }
  return output;
}
export function History({
  defaultEntity,
  allowedEntities = Object.keys(metrics),
  title = "Observed history",
  stageId,
  relationKey,
}: {
  defaultEntity: string;
  allowedEntities?: string[];
  title?: string;
  stageId?: string;
  relationKey?: string;
}) {
  const [view, setView] = useViewState();
  const requestedEntity = view.historyEntity || defaultEntity;
  const entity =
    Object.hasOwn(metrics, requestedEntity) &&
    allowedEntities.includes(requestedEntity)
      ? requestedEntity
      : defaultEntity;
  const rawRange = view.historyRange || "1h";
  const range = ["1h", "24h", "7d"].includes(rawRange) ? rawRange : "1h";
  const query = useQuery({
    queryKey: ["history", entity, range],
    queryFn: ({ signal }) =>
      get("/api/v1/history", signal, new URLSearchParams({ entity, range })),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const response = record(query.data);
  const payload = record(response.data);
  const rawPoints = rows(response.points ?? payload.points);
  const scopedPoints = rawPoints.map((point) => ({
    ...point,
    data: stageId
      ? record(record(record(point.data).stages)[stageId])
      : relationKey
        ? record(
            rows(record(point.data).relations).find(
              (relation) => relation.key === relationKey,
            ),
          )
        : point.data,
  }));
  const stageDefaults: Record<string, string[]> = {
    "stage:history": [
      "coveredSlot",
      "acceptedSlot",
      "lagSlots",
      "stableTargetSlot",
    ],
    "stage:repair": ["slot", "targetSlot", "height"],
    "stage:catalog": [
      "policies",
      "incomplete",
      "parked",
      "ready",
      "leased",
      "delayed",
      "exhausted",
    ],
    "stage:market": [
      "venues",
      "ready",
      "leased",
      "delayed",
      "exhausted",
      "queueParked",
      "dormant",
    ],
    "stage:datum": [
      "gates",
      "waitingJobs",
      "acceptedUnavailable",
      "dormantJobs",
      "leased",
      "delayed",
      "outage",
    ],
    "stage:resync": ["targets", "complete", "incomplete"],
  };
  const options = relationKey
    ? ["bytes"]
    : stageId
      ? [
          ...new Set([
            ...(Object.hasOwn(stageDefaults, stageId)
              ? stageDefaults[stageId]
              : []),
            ...scopedPoints.flatMap((point) =>
              Object.entries(record(point.data))
                .filter(
                  ([, value]) => value === null || typeof value === "number",
                )
                .map(([key]) => key),
            ),
          ]),
        ]
      : metrics[entity];
  const requestedMetric = view.historyMetric || options[0] || "value";
  const metric = options.includes(requestedMetric)
    ? requestedMetric
    : (options[0] ?? "value");
  const points = chartPoints(
    scopedPoints,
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
    (/slot$/i.test(metric) || counters.has(metric)) &&
    !/Lag/.test(metric) &&
    newest?.value !== null &&
    newest?.value !== undefined &&
    previous?.value !== null &&
    previous?.value !== undefined &&
    elapsed > 0 &&
    newest.value >= previous.value
      ? (newest.value - previous.value) / elapsed
      : null;
  function update(key: "historyEntity" | "metric" | "range", value: string) {
    setView((current) => {
      if (key === "historyEntity")
        return { ...current, historyEntity: value, historyMetric: "" };
      if (key === "metric") return { ...current, historyMetric: value };
      return { ...current, historyRange: value };
    });
  }
  return (
    <Panel
      title={title}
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
            {allowedEntities
              .filter((key) => Object.hasOwn(metrics, key))
              .map((key) => (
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
            {options.map((key) => (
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
                <CartesianGrid stroke="var(--border)" vertical={false} />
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
                  stroke="var(--muted)"
                  fontSize={10}
                />
                <YAxis
                  width={65}
                  tickFormatter={(value) => format(value, metric)}
                  stroke="var(--muted)"
                  fontSize={10}
                />
                <Tooltip
                  contentStyle={{
                    background: "var(--raised)",
                    border: "1px solid var(--border-solid)",
                    borderRadius: 6,
                    color: "var(--foreground)",
                  }}
                  labelFormatter={(value) =>
                    new Date(Number(value)).toLocaleString()
                  }
                  formatter={(value) => [format(value, metric), label(metric)]}
                />
                <Line
                  dataKey="value"
                  type="linear"
                  stroke="var(--accent)"
                  strokeWidth={2}
                  connectNulls={false}
                  dot={{ r: 2.2, fill: "var(--accent)", strokeWidth: 0 }}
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
          Observed {counters.has(metric) ? "rate" : "advance"} · {format(rate)}{" "}
          {counters.has(metric) ? "per second" : "slots/s"} across{" "}
          {format(elapsed)}s between the latest valid samples.
        </p>
      ) : null}
      {stageId ? (
        <p className="note">
          Stage history is scoped to {stageId}. Missing stage evidence stays a
          gap.
        </p>
      ) : null}
      {relationKey ? (
        <p className="note">
          Relation history tracks this exact source key among the top retained
          relations. Cohort membership changes remain gaps; table totals include
          indexes and TOAST.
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

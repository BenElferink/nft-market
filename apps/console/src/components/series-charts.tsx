"use client";

import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { formatAxisTime, formatBytes, formatCpu } from "@/lib/format";
import { downsample, extent, plottable, type PlotPoint } from "@/lib/series";
import type { SeriesRange, SeriesSnapshot } from "@/lib/types";

const SERIES = [
  { key: "cpuMillis", label: "CPU", color: "#7dd3fc", format: formatCpu },
  { key: "memoryBytes", label: "Memory", color: "#d8b4fe", format: formatBytes },
  { key: "diskUsedBytes", label: "Disk", color: "#f6c453", format: formatBytes },
] as const;

interface TooltipPayload {
  active?: boolean;
  payload?: ReadonlyArray<{ value?: unknown; payload?: { label?: string } }>;
  label?: unknown;
}

function ChartTooltip({
  active,
  payload,
  label,
  format,
}: TooltipPayload & { format: (value: number | null) => string }) {
  if (!active) return null;
  const raw = payload?.[0]?.value;
  const value = typeof raw === "number" && Number.isFinite(raw) ? raw : null;
  const pointLabel = payload?.[0]?.payload?.label;
  const timeLabel = pointLabel || (typeof label === "string" && label ? label : "Unknown time");
  return (
    <div className="tooltip">
      <p>{timeLabel}</p>
      <p>{format(value)}</p>
    </div>
  );
}

function chartRows(points: readonly PlotPoint[], range: SeriesRange) {
  return downsample(points, 160).map((point, index) => ({
    index,
    label: point.t ? formatAxisTime(point.t, range) : "Unknown",
    value: point.value,
  }));
}

function MetricChart({
  label,
  color,
  format,
  points,
  range,
}: {
  label: string;
  color: string;
  format: (value: number | null) => string;
  points: readonly PlotPoint[];
  range: SeriesRange;
}) {
  const stats = extent(points.map((point) => point.value));
  const rows = chartRows(points, range);
  return (
    <figure className="panel" aria-label={`${label} over ${range}`}>
      <figcaption>
        {label}
        <span className="meta">
          {" "}
          · Latest {format(stats.latest)} · Min {format(stats.min)} · Max {format(stats.max)}
        </span>
      </figcaption>
      {stats.latest == null ? (
        <p>No numeric samples in this range.</p>
      ) : (
        <div className="chart-frame">
          <ResponsiveContainer width="100%" height="100%">
            <LineChart data={rows} margin={{ top: 8, right: 8, left: 0, bottom: 0 }}>
              <CartesianGrid stroke="#334155" strokeDasharray="3 3" />
              <XAxis
                dataKey="index"
                tickFormatter={(index) => rows[Number(index)]?.label ?? ""}
                interval="preserveStartEnd"
                tick={{ fill: "#b7c3d1", fontSize: 11 }}
                minTickGap={24}
              />
              <YAxis
                tickFormatter={(value) => format(typeof value === "number" ? value : null)}
                width={64}
                tick={{ fill: "#b7c3d1", fontSize: 11 }}
              />
              <Tooltip content={<ChartTooltip format={format} />} />
              <Line type="monotone" dataKey="value" name={label} stroke={color} dot={false} connectNulls={false} isAnimationActive={false} />
            </LineChart>
          </ResponsiveContainer>
        </div>
      )}
    </figure>
  );
}

export interface SeriesChartsProps {
  series: SeriesSnapshot;
  selected: SeriesRange;
}

export function SeriesCharts({ series, selected }: SeriesChartsProps) {
  const sourceText =
    series.source === "monitoring"
      ? "Cloud Monitoring"
      : series.source === "samples"
        ? "Partial: charts use console samples because Cloud Monitoring is unavailable."
        : "Metrics source unavailable. No usage is shown for this range.";
  return (
    <section className="stack" aria-label="Cluster charts">
      <p className={series.source === "monitoring" ? "meta" : "banner warn"} role="status">
        {sourceText}
      </p>
      {series.range != null && series.range !== selected ? (
        <p className="banner warn">The server returned the {series.range} range.</p>
      ) : null}
      {series.omitted > 0 ? (
        <p className="banner warn">
          {series.omitted} chart {series.omitted === 1 ? "point was" : "points were"} omitted because they were incomplete.
        </p>
      ) : null}
      {series.source === "unavailable" ? null : series.points == null ? (
        <p className="banner warn">Chart samples are unavailable.</p>
      ) : series.points.length === 0 ? (
        <p>No samples in this range.</p>
      ) : (
        <div className="charts">
          {SERIES.map((item) => (
            <MetricChart
              key={item.key}
              label={item.label}
              color={item.color}
              format={item.format}
              points={plottable(series.points ?? [], item.key)}
              range={series.range ?? selected}
            />
          ))}
        </div>
      )}
    </section>
  );
}

"use client";

import type { ReactNode } from "react";
import { Badge, type BadgeVariant } from "@/components/badge";
import { TipAge } from "@/components/protocol-tip-age";
import {
  TIP_STATUS_LABEL,
  formatSlot,
  formatSlotDistance,
  tipSeries,
  type ProtocolTip,
  type TipPoint,
  type TipStatus,
} from "@/lib/protocol";
import { useLiveTip } from "@/lib/use-live-tip";

const TIP_VARIANT: Record<TipStatus, BadgeVariant> = { ok: "up", stale: "accent", unavailable: "default" };
const TIP_DOT: Record<TipStatus, string> = { ok: "bg-up", stale: "bg-warning", unavailable: "bg-muted" };

function Stat({ label, value, testId, valueClass, className, children }: { label: string; value: string; testId: string; valueClass?: string; className?: string; children?: ReactNode }) {
  return (
    <div className={`min-w-0 ${className ?? ""}`} data-testid={testId}>
      <dt className="text-xs text-muted">{label}</dt>
      <dd className={`mt-1 break-words text-base font-semibold tabular sm:text-lg ${valueClass ?? ""}`}>{value}</dd>
      {children}
    </div>
  );
}

const SPARK_W = 120;
const SPARK_H = 32;

/** A tiny trend line. Null samples break the line so gaps stay visible; fewer than two real samples show no trend. */
function Sparkline({ points, name, unit, colorClass }: { points: TipPoint[]; name: string; unit: string; colorClass: string }) {
  const known = points.filter(point => point.value != null);
  if (known.length < 2) return <p className="mt-2 text-xs text-muted" data-testid="spark-empty">No trend yet</p>;
  const values = known.map(point => point.value as number);
  const min = Math.min(...values);
  const max = Math.max(...values);
  const first = points[0].at;
  const span = Math.max(1, points[points.length - 1].at - first);
  const coords = points.map(point => ({
    x: 2 + ((point.at - first) / span) * (SPARK_W - 4),
    y: point.value == null ? null : SPARK_H - 4 - ((point.value - min) / Math.max(1, max - min)) * (SPARK_H - 8),
  }));
  const path = coords
    .map((c, i) => (c.y == null ? "" : `${i > 0 && coords[i - 1].y != null ? "L" : "M"}${c.x.toFixed(1)},${c.y.toFixed(1)}`))
    .filter(Boolean)
    .join(" ");
  const gaps = points.length - known.length;
  const label = `${name}: ${known.length} samples over the last 24 hours, latest ${formatSlot(String(values[values.length - 1]))} ${unit}${gaps ? `, ${gaps} missing` : ""}`;
  return (
    <svg viewBox={`0 0 ${SPARK_W} ${SPARK_H}`} role="img" aria-label={label} className={`mt-2 h-8 w-full max-w-40 ${colorClass}`} preserveAspectRatio="none" data-testid="spark">
      <path d={path} fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
      {coords.map((c, i) => (c.y == null ? null : <circle key={i} cx={c.x} cy={c.y} r="1.4" fill="currentColor" />))}
    </svg>
  );
}

export function ChainTip({ initial, chain, network, loadedAt }: { initial: ProtocolTip; chain: string; network: string; loadedAt: number }) {
  const { tip, failed } = useLiveTip({ initial, chain, network, loadedAt });
  const headingId = `tip-${chain}`;
  return (
    <section aria-labelledby={headingId} className="surface-panel space-y-3 p-3 sm:p-4" data-testid="chain-tip" data-status={tip.status}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <h3 id={headingId} className="text-base font-semibold tracking-tight">Chain tip</h3>
        <Badge variant={TIP_VARIANT[tip.status]} data-testid="tip-status">
          <span aria-hidden="true" className={`mr-1.5 inline-block size-2 rounded-full ${TIP_DOT[tip.status]}`} data-testid="tip-dot" />
          {TIP_STATUS_LABEL[tip.status]}
        </Badge>
        <TipAge observedAt={tip.observedAt} />
        {failed ? <span role="status" className="text-xs text-warning" data-testid="tip-poll-failed">Update failed, retrying</span> : null}
      </div>
      <dl className="grid grid-cols-2 gap-x-3 gap-y-4 lg:grid-cols-3">
        {/* Spans the full row below lg so three cells never leave a hole in the two-column layout. */}
        <Stat testId="tip-observed" className="col-span-2 lg:col-span-1" label={tip.status === "ok" ? "Observed live slot" : "Last observed slot"} value={formatSlot(tip.observedSlot)}>
          <p className="mt-1 text-xs text-muted" data-testid="tip-stability-note">
            Stable target = observed slot − {tip.stabilitySlots.toLocaleString("en-US")} slots
          </p>
        </Stat>
        <Stat testId="tip-covered" label="Covered through" value={formatSlot(tip.coveredSlot)}>
          <Sparkline points={tipSeries(tip.history, "coveredSlot")} name="Covered slot" unit="slot" colorClass="text-up" />
        </Stat>
        <Stat testId="tip-distance" label="Distance to target" value={formatSlotDistance(tip.distanceSlots)} valueClass="text-accent">
          <Sparkline points={tipSeries(tip.history, "distanceSlots")} name="Distance to target" unit="slots" colorClass="text-accent" />
        </Stat>
      </dl>
    </section>
  );
}

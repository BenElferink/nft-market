"use client";

import { useId, useMemo } from "react";
import type { ChainId, Offer } from "@aggro/types";
import { compactNumber, formatAda } from "@aggro/tx";
import { collectionOfferDepth, depthPlot, offerMeetsFloor } from "@/lib/offer-depth";

const W = 640;
const H = 280;
const PAD = { l: 48, r: 18, t: 14, b: 36 };
const DOWN = "var(--down)";
const UP = "var(--up)";
const downFill = "color-mix(in srgb, var(--down) 22%, transparent)";
const upFill = "color-mix(in srgb, var(--up) 22%, transparent)";

function xAt(value: number, xMin: number, xMax: number): number {
  const span = xMax - xMin || 1;
  return PAD.l + ((value - xMin) / span) * (W - PAD.l - PAD.r);
}

function yAt(value: number, yMax: number): number {
  const max = yMax || 1;
  return PAD.t + (1 - value / max) * (H - PAD.t - PAD.b);
}

const MAX_MARKERS = 60;
/** Rough width of one axis character at 11px, and the gap kept between two labels. */
const LABEL_CHAR = 6.6;
const LABEL_GAP = 10;

export function OfferDepthChart({
  offers,
  floorLovelace,
  chain,
  partial = false,
}: {
  offers: readonly Offer[];
  floorLovelace?: string;
  chain?: ChainId;
  partial?: boolean;
}) {
  const clip = useId().replace(/:/g, "");
  const money = (amount: bigint | string) => formatAda(amount, chain);
  const levels = useMemo(() => collectionOfferDepth(offers), [offers]);
  const plot = useMemo(() => depthPlot(levels, floorLovelace), [levels, floorLovelace]);
  const best = levels[0];
  const total = levels.at(-1)?.cumulativeLovelace;
  const count = offers.length;
  const floorPx = plot.floorX != null ? xAt(plot.floorX, plot.xMin, plot.xMax) : null;
  const split = floorPx != null;
  const downClip = `${clip}-below`;
  const upClip = `${clip}-at`;

  const area = useMemo(() => {
    if (plot.points.length === 0) return "";
    const { xMin, xMax, yMax, points } = plot;
    const first = points[0];
    if (!first) return "";
    const parts = [`M ${xAt(xMin, xMin, xMax)} ${yAt(first.y, yMax)}`];
    let prevY = first.y;
    for (const point of points) {
      parts.push(`L ${xAt(point.x, xMin, xMax)} ${yAt(prevY, yMax)}`);
      parts.push(`L ${xAt(point.x, xMin, xMax)} ${yAt(point.y, yMax)}`);
      prevY = point.y;
    }
    const last = points.at(-1)!;
    parts.push(`L ${xAt(last.x, xMin, xMax)} ${yAt(0, yMax)}`);
    parts.push(`L ${xAt(xMin, xMin, xMax)} ${yAt(0, yMax)} Z`);
    return parts.join(" ");
  }, [plot]);

  const line = useMemo(() => {
    if (plot.points.length === 0) return "";
    const { xMin, xMax, yMax, points } = plot;
    const first = points[0];
    if (!first) return "";
    const parts = [`M ${xAt(xMin, xMin, xMax)} ${yAt(first.y, yMax)}`];
    let prevY = first.y;
    for (const point of points) {
      parts.push(`L ${xAt(point.x, xMin, xMax)} ${yAt(prevY, yMax)}`);
      parts.push(`L ${xAt(point.x, xMin, xMax)} ${yAt(point.y, yMax)}`);
      prevY = point.y;
    }
    return parts.join(" ");
  }, [plot]);

  // The curve keeps every level; markers (and their tooltips) are capped so a long list stays light.
  const markers = useMemo(() => {
    const { points } = plot;
    if (points.length <= MAX_MARKERS) return points;
    const step = (points.length - 1) / (MAX_MARKERS - 1);
    return Array.from({ length: MAX_MARKERS }, (_, index) => points[Math.round(index * step)]!);
  }, [plot]);

  const ticks = useMemo(() => {
    const { yMax } = plot;
    return [0, yMax / 2, yMax].map((value) => ({
      value,
      y: yAt(value, yMax),
      label: value === 0 ? "0" : compactNumber(Math.round(value)),
    }));
  }, [plot]);

  // The lowest and highest bid price under the curve. Both are kept only when they fit side by side;
  // when the levels sit close together the highest (the best bid) stays and the lowest is left to its tooltip.
  const axisLabels = useMemo(() => {
    const { points, xMin, xMax, floorX } = plot;
    const first = points[0];
    const last = points.at(-1);
    if (!first || !last) return [];
    const place = (id: string, text: string, at: number, anchor: "start" | "middle" | "end") => {
      const width = text.length * LABEL_CHAR;
      const left = anchor === "start" ? at : anchor === "end" ? at - width : at - width / 2;
      const start = Math.min(Math.max(left, 0), W - width);
      return { id, text, anchor: "start" as const, x: start, start, end: start + width };
    };
    const lowest = place("low", money(first.level.priceLovelace), xAt(first.x, xMin, xMax), floorX != null ? "start" : points.length > 1 ? "start" : "middle");
    if (points.length === 1) return [lowest];
    const highest = place("high", money(last.level.priceLovelace), xAt(last.x, xMin, xMax), "end");
    return lowest.end + LABEL_GAP <= highest.start ? [lowest, highest] : [highest];
    // eslint-disable-next-line react-hooks/exhaustive-deps -- `money` only follows `chain`
  }, [plot, chain]);

  return (
    <section data-testid="offer-depth-chart" className="glass flex min-h-[16rem] flex-col p-3 sm:p-4">
      <div className="mb-3 flex flex-wrap items-end justify-between gap-2">
        <div>
          <p className="text-[11px] uppercase tracking-[0.18em] text-muted">Depth</p>
          <h2 className="text-sm font-semibold tracking-tight">Collection offers</h2>
        </div>
        {count > 0 ? (
          <p className="text-xs text-muted">
            {count} {partial ? "loaded " : ""}bid{count === 1 ? "" : "s"}
            {best ? ` • best ${money(best.priceLovelace)}` : ""}
            {total ? ` • ${money(total)} ${partial ? "loaded" : "total"}` : ""}
          </p>
        ) : null}
      </div>
      {plot.points.length === 0 ? (
        <p className="m-auto text-sm text-muted">No collection offers to chart.</p>
      ) : (
        <svg viewBox={`0 0 ${W} ${H}`} className="mt-1 w-full flex-1" role="img" aria-label="Collection offer depth">
          {split ? (
            <defs>
              <clipPath id={downClip}>
                <rect
                  x={PAD.l}
                  y={PAD.t}
                  width={Math.max(0, floorPx - PAD.l)}
                  height={H - PAD.t - PAD.b}
                />
              </clipPath>
              <clipPath id={upClip}>
                <rect
                  x={floorPx}
                  y={PAD.t}
                  width={Math.max(0, W - PAD.r - floorPx)}
                  height={H - PAD.t - PAD.b}
                />
              </clipPath>
            </defs>
          ) : null}
          {ticks.map((tick) => (
            <g key={tick.label}>
              <line
                x1={PAD.l}
                x2={W - PAD.r}
                y1={tick.y}
                y2={tick.y}
                stroke="var(--border)"
                strokeWidth="1"
              />
              <text
                x={PAD.l - 8}
                y={tick.y + 3}
                textAnchor="end"
                className="fill-muted"
                fontSize="11"
              >
                {tick.label}
              </text>
            </g>
          ))}
          {split ? (
            <>
              <path d={area} fill={downFill} clipPath={`url(#${downClip})`} data-segment="below" />
              <path d={area} fill={upFill} clipPath={`url(#${upClip})`} data-segment="at" />
              <path
                d={line}
                fill="none"
                stroke={DOWN}
                strokeWidth="2"
                strokeLinejoin="round"
                clipPath={`url(#${downClip})`}
                data-segment="below"
              />
              <path
                d={line}
                fill="none"
                stroke={UP}
                strokeWidth="2"
                strokeLinejoin="round"
                clipPath={`url(#${upClip})`}
                data-segment="at"
              />
            </>
          ) : (
            <>
              <path d={area} fill={downFill} data-segment="below" />
              <path d={line} fill="none" stroke={DOWN} strokeWidth="2" strokeLinejoin="round" data-segment="below" />
            </>
          )}
          {plot.floorX != null ? (
            <g>
              <line
                x1={xAt(plot.floorX, plot.xMin, plot.xMax)}
                x2={xAt(plot.floorX, plot.xMin, plot.xMax)}
                y1={PAD.t}
                y2={H - PAD.b}
                stroke="var(--muted)"
                strokeDasharray="4 4"
                strokeWidth="1.25"
              />
              <text
                x={xAt(plot.floorX, plot.xMin, plot.xMax) + 6}
                y={PAD.t + 12}
                className="fill-muted"
                fontSize="11"
              >
                Floor {money(floorLovelace ?? "0")}
              </text>
            </g>
          ) : null}
          {markers.map((point) => {
            const atFloor = offerMeetsFloor(point.level.priceLovelace, floorLovelace);
            return (
              <circle
                key={point.level.priceLovelace}
                cx={xAt(point.x, plot.xMin, plot.xMax)}
                cy={yAt(point.y, plot.yMax)}
                r="4"
                fill={atFloor ? UP : DOWN}
                data-tone={atFloor ? "up" : "down"}
              >
                <title>
                  {money(point.level.priceLovelace)} • {point.level.count} bid
                  {point.level.count === 1 ? "" : "s"} • {money(point.level.cumulativeLovelace)} at or better
                </title>
              </circle>
            );
          })}
          {axisLabels.map(label => (
            <text key={label.id} x={label.x} y={H - 12} textAnchor={label.anchor} className="fill-muted" fontSize="11" data-axis-label={label.id}>
              {label.text}
            </text>
          ))}
        </svg>
      )}
    </section>
  );
}

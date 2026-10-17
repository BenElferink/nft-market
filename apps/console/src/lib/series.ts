import type { SeriesPoint } from "@/lib/types";

export interface Extent {
  min: number | null;
  max: number | null;
  latest: number | null;
}

export function extent(values: ReadonlyArray<number | null>): Extent {
  let min: number | null = null;
  let max: number | null = null;
  let latest: number | null = null;
  for (const value of values) {
    if (value == null) continue;
    latest = value;
    min = min == null ? value : Math.min(min, value);
    max = max == null ? value : Math.max(max, value);
  }
  return { min, max, latest };
}

export interface PlotPoint {
  t: string | null;
  value: number | null;
}

export function downsample(points: readonly PlotPoint[], buckets: number): PlotPoint[] {
  if (buckets < 1 || points.length <= buckets) return points.slice();
  const size = Math.ceil(points.length / buckets);
  const result: PlotPoint[] = [];
  for (let index = 0; index < points.length; index += size) {
    const slice = points.slice(index, index + size);
    let min = slice[0];
    let max = slice[0];
    let any = false;
    for (const point of slice) {
      if (point.value == null) continue;
      any = true;
      if (min?.value == null || point.value < min.value) min = point;
      if (max?.value == null || point.value > max.value) max = point;
    }
    if (!any || !min || !max) {
      result.push(slice[Math.floor(slice.length / 2)] ?? { t: null, value: null });
      continue;
    }
    const ordered = min.t != null && max.t != null && min.t > max.t ? [max, min] : [min, max];
    result.push(ordered[0]);
    if (ordered[1] !== ordered[0]) result.push(ordered[1]);
  }
  return result;
}

export function plottable(points: readonly SeriesPoint[], key: "cpuMillis" | "memoryBytes" | "diskUsedBytes"): PlotPoint[] {
  return points.map((point) => ({ t: point.t, value: point[key] }));
}

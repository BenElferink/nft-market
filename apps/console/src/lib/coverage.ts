import type { PostgresDisk, QueueCounts, WorkWindow } from "@/lib/types";

export function isCovered(value: string | null): boolean {
  return value === "ok";
}

export function coverageLabel(value: string | null): string {
  if (value === "ok") return "OK";
  if (value === "unavailable") return "Unavailable";
  if (value === "partial") return "Partial";
  if (value == null || value === "") return "Unknown";
  return `Partial (${value})`;
}

export function usageFraction(used: number | null, request: number | null): number | null {
  if (used == null || request == null || request <= 0) return null;
  return used / request;
}

export function diskUsedRatio(disk: PostgresDisk): number | null {
  if (!isCovered(disk.coverage)) return null;
  if (disk.volumeUsedBytes == null || disk.pvcCapacityBytes == null || disk.pvcCapacityBytes <= 0) return null;
  return disk.volumeUsedBytes / disk.pvcCapacityBytes;
}

export function diskLogicalRatio(disk: PostgresDisk): number | null {
  if (!isCovered(disk.coverage)) return null;
  if (disk.logicalBytes == null || disk.pvcCapacityBytes == null || disk.pvcCapacityBytes <= 0) return null;
  return disk.logicalBytes / disk.pvcCapacityBytes;
}

export function progressFraction(
  progress: number | null,
  completed: number | null,
  pending: number | null,
): number | null {
  if (progress != null) {
    if (progress < 0) return null;
    if (progress <= 1) return progress;
    if (progress <= 100) return progress / 100;
    return null;
  }
  if (completed == null || pending == null) return null;
  const total = completed + pending;
  if (total === 0) return 1;
  return completed / total;
}

export function windowFraction(window: WorkWindow): number | null {
  return progressFraction(window.progress, window.completed, window.pending);
}

export function streamFraction(cursorSlot: number | null, tipSlot: number | null): number | null {
  if (cursorSlot == null || tipSlot == null || tipSlot <= 0) return null;
  return Math.min(1, Math.max(0, cursorSlot / tipSlot));
}

export function queueIsKnown(
  queue: QueueCounts,
): queue is QueueCounts & { ready: number; leased: number; delayed: number; unfinished: number } {
  return queue.ready != null && queue.leased != null && queue.delayed != null && queue.unfinished != null;
}

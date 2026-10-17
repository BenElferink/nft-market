import type { ReactNode } from "react";
import { formatTimestamp } from "@/lib/format";
import type { PollSnapshot } from "@/lib/types";

export function PollRegion<T>({
  snapshot,
  loadingLabel,
  children,
}: {
  snapshot: PollSnapshot<T>;
  loadingLabel: string;
  children: (data: T) => ReactNode;
}) {
  if (snapshot.data === null) {
    if (snapshot.status === "error") {
      return <p role="alert">{snapshot.error ?? "Could not load this view."}</p>;
    }
    return <p role="status">{loadingLabel}</p>;
  }
  return (
    <div className="stack">
      {snapshot.status === "stale" ? (
        <p role="status" className="banner warn">
          This view is stale. The latest refresh failed. {snapshot.error}
        </p>
      ) : null}
      {snapshot.updatedAt != null ? <p className="meta">Updated {formatTimestamp(snapshot.updatedAt)}</p> : null}
      {children(snapshot.data)}
    </div>
  );
}

export function OmittedNote({ count }: { count: number }) {
  if (count <= 0) return null;
  return (
    <p className="banner warn" role="status">
      {count} {count === 1 ? "row was" : "rows were"} omitted because they were incomplete.
    </p>
  );
}

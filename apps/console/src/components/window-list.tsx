import { windowFraction } from "@/lib/coverage";
import { formatCount, formatPercent } from "@/lib/format";
import { Meter } from "@/components/meter";
import type { WorkWindow } from "@/lib/types";

export function WindowList({ windows, emptyLabel }: { windows: WorkWindow[]; emptyLabel: string }) {
  if (windows.length === 0) return <p>{emptyLabel}</p>;
  return (
    <ol className="stack">
      {windows.map((item, index) => {
        const fraction = windowFraction(item);
        return (
          <li key={`${item.id}-${index}`} className="panel">
            <h3 className="break-all">Window {item.id}</h3>
            <dl className="kv">
              <dt>Start slot</dt>
              <dd>{formatCount(item.startSlot)}</dd>
              <dt>End slot</dt>
              <dd>{formatCount(item.endSlot)}</dd>
              <dt>Pending assets</dt>
              <dd>{formatCount(item.pending)}</dd>
              <dt>Completed</dt>
              <dd>{formatCount(item.completed)}</dd>
            </dl>
            <Meter
              label={`Window ${item.id} progress`}
              fraction={fraction}
              valueText={fraction == null ? "Progress unknown" : formatPercent(fraction)}
            />
          </li>
        );
      })}
    </ol>
  );
}

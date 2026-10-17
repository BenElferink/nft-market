import { queueIsKnown } from "@/lib/coverage";
import { formatCount } from "@/lib/format";
import type { QueueCounts } from "@/lib/types";

function queueMeter(queue: QueueCounts) {
  if (!queueIsKnown(queue)) return <div className="meter unknown" aria-hidden="true" />;
  const total = Math.max(queue.unfinished, queue.ready + queue.leased + queue.delayed);
  if (total === 0) return <p className="meta">Idle</p>;
  return (
    <div className="meter" aria-hidden="true">
      <span className="seg-ready" style={{ width: `${(queue.ready / total) * 100}%` }} />
      <span className="seg-leased" style={{ width: `${(queue.leased / total) * 100}%` }} />
      <span className="seg-delayed" style={{ width: `${(queue.delayed / total) * 100}%` }} />
    </div>
  );
}

export function QueueCard({ name, queue }: { name: string; queue: QueueCounts }) {
  const headingId = `queue-${name.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`;

  return (
    <section className="panel" aria-labelledby={headingId}>
      <h3 id={headingId}>{name}</h3>
      {queueIsKnown(queue) ? null : <p className="banner warn">Queue counts are incomplete.</p>}
      <dl className="kv">
        <dt>Ready</dt>
        <dd>{formatCount(queue.ready)}</dd>
        <dt>Leased</dt>
        <dd>{formatCount(queue.leased)}</dd>
        <dt>Delayed</dt>
        <dd>{formatCount(queue.delayed)}</dd>
        <dt>Unfinished</dt>
        <dd>{formatCount(queue.unfinished)}</dd>
      </dl>
      {queueMeter(queue)}
    </section>
  );
}

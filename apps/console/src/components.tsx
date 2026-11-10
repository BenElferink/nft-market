import { useId, type ReactNode } from "react";
import { ArrowUpRight, Clock3, CircleAlert } from "lucide-react";
import { useViewState } from "./ViewState";
import {
  age,
  format,
  identifier,
  label,
  record,
  rows,
  time,
  type RecordData,
} from "./format";

export function Panel({
  title,
  number,
  children,
  extra,
  className = "",
}: {
  title: string;
  number?: string;
  children: ReactNode;
  extra?: ReactNode;
  className?: string;
}) {
  const id = useId();
  return (
    <section className={`panel ${className}`} aria-labelledby={id}>
      <div className="panel-head">
        <h2 id={id}>
          {number ? <span>{number}</span> : null}
          {title}
        </h2>
        {extra}
      </div>
      {children}
    </section>
  );
}
export function Badge({ status }: { status: unknown }) {
  const text = typeof status === "string" ? status : "unknown";
  return (
    <span className={`badge status-${text.replace(/[^a-z]/g, "")}`}>
      <span aria-hidden="true">●</span> {label(text)}
    </span>
  );
}
export function Freshness({
  observation,
  compact = false,
}: {
  observation: unknown;
  compact?: boolean;
}) {
  const o = record(observation);
  return (
    <div className={`freshness ${compact ? "compact" : ""}`}>
      <Badge status={o.status} />
      <span>
        <Clock3 size={12} aria-hidden="true" /> Sampled {age(o.sampledAt)}
        <small title={time(o.lastSuccessAt)}>
          Last success · {age(o.lastSuccessAt)}
        </small>
      </span>
      {!compact ? (
        <span className="source-name">
          {format(o.source)}
          <small>Every {format(o.intervalSeconds)}s</small>
        </span>
      ) : null}
    </div>
  );
}
export function Notice({
  children,
  alert = false,
}: {
  children: ReactNode;
  alert?: boolean;
}) {
  return (
    <div className="notice" role={alert ? "alert" : "status"}>
      <CircleAlert size={17} aria-hidden="true" />
      <div>{children}</div>
    </div>
  );
}
export function Metric({
  title,
  value,
  field,
  hint,
}: {
  title: string;
  value: unknown;
  field?: string;
  hint?: ReactNode;
}) {
  return (
    <article className="metric">
      <span className="eyebrow">{title}</span>
      <strong>{format(value, field)}</strong>
      {hint ? <small>{hint}</small> : null}
    </article>
  );
}
export function DetailLink({
  kind,
  entity,
  children,
}: {
  kind: string;
  entity?: string;
  children: ReactNode;
}) {
  const [, setView] = useViewState();
  return (
    <button
      type="button"
      className="cell-link"
      onClick={() =>
        setView((current) => ({
          ...current,
          detail: { kind, entity: entity ?? "", cursor: "" },
        }))
      }
    >
      {children}
      <ArrowUpRight size={12} aria-hidden="true" />
    </button>
  );
}
export function DataTable({
  data,
  name,
  kind,
  filter = "",
  columns,
}: {
  data: unknown;
  name: string;
  kind?: string;
  filter?: string;
  columns?: string[];
}) {
  if (!Array.isArray(data))
    return <p className="empty">Collection unavailable in this sample.</p>;
  const items = rows(data).filter(
    (row) =>
      !filter ||
      JSON.stringify(row)
        .toLocaleLowerCase()
        .includes(filter.toLocaleLowerCase()),
  );
  if (!items.length)
    return (
      <p className="empty">
        {filter
          ? "No records match these filters."
          : "No records returned in this sample."}
      </p>
    );
  const discovered = [...new Set(items.flatMap(Object.keys))];
  const primary = ["name", "id", "policyId", "pipeline", "queue"].find((key) =>
    discovered.includes(key),
  );
  const keys =
    columns?.filter((key) => items.some((row) => key in row)) ??
    (primary
      ? [primary, ...discovered.filter((key) => key !== primary)]
      : discovered);
  if (!keys.length) return <p className="empty">No fields available.</p>;
  return (
    <div
      className="table-wrap"
      role="region"
      aria-label={`${name} table`}
      tabIndex={0}
    >
      <table>
        <caption className="sr-only">{name}</caption>
        <thead>
          <tr>
            {keys.map((key) => (
              <th scope="col" key={key}>
                {label(key)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {items.map((row, i) => (
            <tr key={`${identifier(row)}-${i}`}>
              {keys.map((key, column) => (
                <td key={key}>
                  {kind && column === 0 ? (
                    <DetailLink
                      kind={kind}
                      entity={
                        kind === "workloads" &&
                        row.namespace &&
                        row.kind &&
                        row.name
                          ? `${row.namespace}/${row.kind}/${row.name}`
                          : identifier(row)
                      }
                    >
                      {format(row[key], key)}
                    </DetailLink>
                  ) : (
                    <Value value={row[key]} field={key} />
                  )}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
export function Value({
  value,
  field = "",
}: {
  value: unknown;
  field?: string;
}) {
  if (value !== null && typeof value === "object")
    return (
      <details className="inline-details">
        <summary>{format(value)}</summary>
        <DataContent data={value} title={label(field)} />
      </details>
    );
  if (
    (/(?:At|Timestamp|Until|_at|_until)$/i.test(field) ||
      /^(?:lastVacuum|lastAutovacuum|lastAnalyze|lastAutoanalyze)$/i.test(
        field,
      )) &&
    (typeof value === "string" || typeof value === "number")
  ) {
    const milliseconds = typeof value === "number" ? value : Date.parse(value);
    const timestamp =
      Number.isFinite(milliseconds) &&
      milliseconds > 0 &&
      milliseconds <= 8.64e15
        ? new Date(milliseconds).toISOString()
        : null;
    if (timestamp)
      return (
        <time dateTime={timestamp} title={time(timestamp)}>
          {age(timestamp)}
        </time>
      );
    return <span className="unknown">Not recorded</span>;
  }
  if (field === "status" || field === "phase" || field === "tipStatus")
    return <Badge status={value} />;
  return (
    <span className={value === null || value === undefined ? "unknown" : ""}>
      {format(value, field)}
    </span>
  );
}
export function DataContent({
  data,
  title = "Evidence",
  filter = "",
}: {
  data: unknown;
  title?: string;
  filter?: string;
}) {
  if (Array.isArray(data))
    return data.some((value) => value === null || typeof value !== "object") ? (
      <ul>
        {data.map((value, index) => (
          <li key={index}>
            <Value value={value} />
          </li>
        ))}
      </ul>
    ) : (
      <DataTable data={data} name={title} filter={filter} />
    );
  const entries = Object.entries(record(data));
  if (!entries.length)
    return <p className="empty">No evidence available for this sample.</p>;
  const scalars = entries.filter(
    ([, value]) => value === null || typeof value !== "object",
  );
  const collections = entries.filter(
    ([, value]) => value !== null && typeof value === "object",
  );
  return (
    <>
      {scalars.length ? (
        <dl className="data-grid">
          {scalars.map(([key, value]) => (
            <div key={key}>
              <dt>{label(key)}</dt>
              <dd>
                <Value value={value} field={key} />
              </dd>
            </div>
          ))}
        </dl>
      ) : null}
      {collections.map(([key, value]) => (
        <section className="data-section" key={key}>
          <h3>{label(key)}</h3>
          <DataContent data={value} title={label(key)} filter={filter} />
        </section>
      ))}
    </>
  );
}
export function Observation({
  value,
  title,
  children,
}: {
  value: unknown;
  title: string;
  children?: (data: RecordData) => ReactNode;
}) {
  const observation = record(value);
  const data = record(observation.data);
  const exists = observation.data !== null && observation.data !== undefined;
  return (
    <Panel
      title={title}
      extra={<span className="chip">{format(observation.source)}</span>}
    >
      <Freshness observation={observation} />
      {observation.reason ? (
        <p className="source-reason">{format(observation.reason)}</p>
      ) : null}
      {exists ? (
        children ? (
          children(data)
        ) : (
          <DataContent data={observation.data} title={title} />
        )
      ) : (
        <p className="empty">
          No source data is available. Values remain unknown.
        </p>
      )}
    </Panel>
  );
}

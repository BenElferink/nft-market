import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
import {
  ArrowUpRight,
  Database,
  LockKeyhole,
  ShieldCheck,
  X,
} from "lucide-react";
import { get } from "./api";
import {
  Badge,
  DataContent,
  DataTable,
  DetailLink,
  Freshness,
  Metric,
  Notice,
  Observation,
  Panel,
  Value,
} from "./components";
import {
  format,
  label,
  numeric,
  record,
  rows,
  type RecordData,
} from "./format";
import { History } from "./history";
import { useInspector } from "./useInspector";

const tabs = [
  "overview",
  "activity",
  "storage",
  "maintenance",
  "durability",
] as const;
const tabPurposes = {
  overview: "Database health",
  activity: "Sessions & blocking",
  storage: "Tables, indexes & volumes",
  maintenance: "Vacuum & table health",
  durability: "WAL, replication & backups",
};
function Capability({
  value,
  name,
  fallback,
}: {
  value: unknown;
  name: string;
  fallback?: unknown;
}) {
  const data = record(value);
  const status = data.status ?? fallback;
  return status === "unsupported" ||
    status === "unavailable" ||
    status === "partial" ? (
    <Notice>
      {name} diagnostics are {format(status)}.{" "}
      {format(
        data.reason ??
          "The local diagnostic capability is not configured. Values remain unknown.",
      )}
    </Notice>
  ) : null;
}
function EvidenceTable({
  data,
  title,
  columns,
  select,
  selected,
}: {
  data: unknown;
  title: string;
  columns: string[];
  select?: (row: RecordData) => void;
  selected?: string;
}) {
  if (!Array.isArray(data))
    return (
      <p className="empty">
        This evidence is unavailable in the current sample.
      </p>
    );
  const items = rows(data);
  const keys = columns.filter((key) => items.some((item) => key in item));
  if (!items.length)
    return <p className="empty">No records returned in this bounded sample.</p>;
  return (
    <div
      className="table-wrap"
      role="region"
      aria-label={`${title} table`}
      tabIndex={0}
    >
      <table>
        <caption className="sr-only">{title}</caption>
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
          {items.map((row, index) => (
            <tr
              key={String(row.key ?? index)}
              className={selected && row.key === selected ? "selected-row" : ""}
            >
              {keys.map((key, column) => (
                <td key={key}>
                  {select && column === 0 ? (
                    <button
                      className="cell-link"
                      onClick={() => select(row)}
                      aria-label={`Inspect ${title === "Sessions" ? `session ${format(row.pid)}` : format(row.relname ?? row.indexrelname ?? row[key])}`}
                    >
                      <Value value={row[key]} field={key} />
                      <ArrowUpRight size={12} aria-hidden="true" />
                    </button>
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
function filterRows(data: unknown, q: string) {
  return Array.isArray(data)
    ? rows(data).filter(
        (row) =>
          !q || JSON.stringify(row).toLowerCase().includes(q.toLowerCase()),
      )
    : undefined;
}
export function DatabaseWorkspace({
  observation,
  filter,
}: {
  observation: unknown;
  filter: string;
}) {
  const [params, setParams] = useSearchParams();
  const rawTab = params.get("tab") ?? "overview";
  const tab = tabs.find((value) => value === rawTab) ?? "overview";
  const data = record(record(observation).data);
  const capabilities = record(data.capabilities);
  const maintenance = record(data.maintenance);
  const durability = record(data.durability);
  const destinations = [
    { tab: "activity", metric: "Sampled sessions", value: data.connections },
    { tab: "storage", metric: "Logical data", value: data.logicalBytes, field: "logicalBytes" },
    {
      tab: "maintenance", metric: "Transaction-ID age",
      value: maintenance.status === "unsupported" || maintenance.status === "unavailable" || capabilities.status === "unsupported"
        ? null : maintenance.databaseXidAge,
    },
    {
      tab: "durability", metric: "Archive failures since statistics reset",
      value: durability.status === "unsupported" || durability.status === "unavailable" || capabilities.status === "unsupported"
        ? null : record(durability.archiver).failedCount,
    },
  ] as const;
  const activity = useQuery({
    queryKey: ["database-activity"],
    enabled: tab === "activity",
    queryFn: ({ signal }) => get("/api/v1/database/activity", signal),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const volumes = useQuery({
    queryKey: ["database-storage"],
    enabled: tab === "storage",
    queryFn: ({ signal }) => get("/api/v1/database/storage", signal),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const exporter = useQuery({
    queryKey: ["database-source", "exporter"],
    enabled: tab === "storage" || tab === "durability",
    queryFn: ({ signal }) => get("/api/v1/exporter", signal),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const backups = useQuery({
    queryKey: ["database-source", "backups"],
    enabled: tab === "durability",
    queryFn: ({ signal }) => get("/api/v1/backups", signal),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  function setTab(value: string) {
    const next = new URLSearchParams(params);
    next.set("tab", value);
    setParams(next);
    requestAnimationFrame(() => {
      const selectedTab = document.getElementById(`db-tab-${value}`);
      selectedTab?.focus();
      selectedTab?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    });
  }
  return (
    <div className="database-workspace">
      <div className="database-title-strip">
        <span>
          <Database size={16} aria-hidden="true" />
          {format(data.database)}
        </span>
        <Freshness observation={observation} compact />
        <span className="chip">READ ONLY</span>
      </div>
      <div
        className="workspace-tabs"
        role="tablist"
        aria-label="Database views"
      >
        {tabs.map((value, index) => (
          <button
            key={value}
            id={`db-tab-${value}`}
            role="tab"
            aria-label={label(value)}
            aria-selected={value === tab}
            aria-controls={`db-panel-${tab}`}
            tabIndex={value === tab ? 0 : -1}
            onClick={() => setTab(value)}
            onKeyDown={(event) => {
              if (
                !["ArrowRight", "ArrowLeft", "Home", "End"].includes(event.key)
              )
                return;
              event.preventDefault();
              const next =
                event.key === "Home"
                  ? 0
                  : event.key === "End"
                    ? tabs.length - 1
                    : (index +
                        (event.key === "ArrowRight" ? 1 : -1) +
                        tabs.length) %
                      tabs.length;
              setTab(tabs[next]);
              document.getElementById(`db-tab-${tabs[next]}`)?.focus();
            }}
          >
            <span className="database-tab-copy">
              <span>{label(value)}</span>
              <small className="database-tab-purpose">{tabPurposes[value]}</small>
            </span>
          </button>
        ))}
      </div>
      <section
        id={`db-panel-${tab}`}
        role="tabpanel"
        aria-labelledby={`db-tab-${tab}`}
      >
        {tab === "overview" ? (
          <>
            <div className="database-metrics">
              <Metric
                title="LOGICAL DATABASE"
                value={data.logicalBytes}
                field="logicalBytes"
                hint="PostgreSQL logical size; separate from allocated volume capacity"
              />
              <Metric
                title="SESSIONS"
                value={data.connections}
                hint="Latest sampled database connections"
              />
              <Metric
                title="TEMPORARY DATA"
                value={data.temporaryBytes}
                field="temporaryBytes"
                hint="Cumulative bytes since statistics reset"
              />
              <Metric
                title="DEADLOCKS"
                value={data.deadlocks}
                hint="Cumulative count; use history to observe changes"
              />
            </div>
            <div className="database-destinations" aria-label="Database areas">
              {destinations.map((destination) => (
                <button
                  key={destination.tab}
                  className="database-destination"
                  aria-label={`Open ${label(destination.tab)}`}
                  onClick={() => setTab(destination.tab)}
                >
                  <span className="database-destination-title">
                    {label(destination.tab)}
                    <ArrowUpRight size={16} aria-hidden="true" />
                  </span>
                  <span className="database-destination-purpose">{tabPurposes[destination.tab]}</span>
                  <span className="database-destination-metric">
                    <strong>{format(destination.value, "field" in destination ? destination.field : "")}</strong>
                    <small>{destination.metric}</small>
                  </span>
                </button>
              ))}
            </div>
            <Capability value={capabilities} name="Advanced database" />
            <div className="database-grid">
              <Panel title="Transactions / cumulative evidence">
                <div className="data-grid">
                  <div>
                    <small>Committed</small>
                    <strong>{format(data.transactionsCommitted)}</strong>
                  </div>
                  <div>
                    <small>Rolled back</small>
                    <strong>{format(data.transactionsRolledBack)}</strong>
                  </div>
                  <div>
                    <small>Statistics reset</small>
                    <Value value={data.statsResetAt} field="statsResetAt" />
                  </div>
                </div>
                <p className="note">
                  Rates use adjacent successful samples and break at statistics
                  resets. Transaction latency is not available from these
                  counters.
                </p>
              </Panel>
              <Panel title="Diagnostic capabilities">
                <DataContent
                  data={capabilities}
                  title="Database diagnostic capabilities"
                />
                <p className="note">
                  Statement statistics remain unsupported. No query text, client
                  address, or application payload is collected.
                </p>
              </Panel>
            </div>
            <History
              defaultEntity="database"
              allowedEntities={["database"]}
              title="Database / observed history"
            />
          </>
        ) : null}
        {tab === "activity" ? (
          activity.isPending ? (
            <Notice>Loading sampled database activity…</Notice>
          ) : activity.isError ? (
            <Notice alert>{activity.error.message}</Notice>
          ) : (
            <Activity observation={activity.data} filter={filter} />
          )
        ) : null}
        {tab === "storage" ? (
          <Storage
            data={data}
            filter={filter}
            volumes={volumes}
            exporter={exporter}
          />
        ) : null}
        {tab === "maintenance" ? (
          <Maintenance data={data} filter={filter} />
        ) : null}
        {tab === "durability" ? (
          <Durability
            data={data}
            filter={filter}
            exporter={exporter}
            backups={backups}
          />
        ) : null}
      </section>
    </div>
  );
}
function Activity({
  observation,
  filter,
}: {
  observation: unknown;
  filter: string;
}) {
  const [params, setParams] = useSearchParams();
  const data = record(record(observation).data);
  const summary = record(data.summary);
  const capability = record(data.capability);
  const selectedKey = params.get("dbSession") ?? "";
  const sessions = rows(data.sessions);
  const selected = sessions.find((row) => row.key === selectedKey);
  const available =
    capability.status === "available" || capability.status === "partial";
  const {
    heading: inspectorHeading,
    close: closeInspector,
    onKeyDown: inspectorKeyDown,
  } = useInspector(selectedKey, "#db-tab-activity", () => {
    const next = new URLSearchParams(params);
    next.delete("dbSession");
    setParams(next);
  });
  function select(row: RecordData) {
    const next = new URLSearchParams(params);
    next.set("dbSession", String(row.key));
    setParams(next);
  }
  function backend(pid: unknown, start: unknown) {
    return sessions.find(
      (session) => session.pid === pid && session.backendStart === start,
    );
  }
  return (
    <>
      <Freshness observation={observation} />
      <Capability value={capability} name="Activity" />
      <div className="database-metrics">
        <Metric
          title="ACTIVE / SESSIONS"
          value={available ? summary.active : null}
          hint={`${format(available ? summary.connections : null)} total / ${format(summary.maxConnections)} configured maximum`}
        />
        <Metric
          title="IDLE IN TRANSACTION"
          value={available ? summary.idleInTransaction : null}
          hint={`${format(summary.oldestTransactionAgeSeconds)} seconds oldest transaction`}
        />
        <Metric
          title="WAITING"
          value={available ? summary.waiting : null}
          hint="Observed wait events"
        />
        <Metric
          title="BLOCKED"
          value={available ? summary.blocked : null}
          hint="Actual blocking relationships below"
        />
      </div>
      {available ? (
        <>
          <Panel
            title="Blocking relationships"
            extra={<span className="chip">PID + backend start identity</span>}
          >
            <div className="blocking-map">
              {rows(data.blockingEdges).map((edge, index) => {
                const blocked = backend(
                  edge.blockedPid,
                  edge.blockedBackendStart,
                );
                const blocker = backend(
                  edge.blockerPid,
                  edge.blockerBackendStart,
                );
                return (
                  <div className="blocking-edge" key={index}>
                    {blocker ? (
                      <button onClick={() => select(blocker)}>
                        PID {format(blocker.pid)}
                        <small>{format(blocker.state)}</small>
                      </button>
                    ) : (
                      <span>
                        {edge.blockerKind === "prepared_transaction"
                          ? "Prepared transaction"
                          : `Backend ${format(edge.blockerPid)}`}
                      </span>
                    )}
                    <span className="blocking-arrow">
                      blocks →<small>{format(edge.waitSeconds)}s waiting</small>
                    </span>
                    {blocked ? (
                      <button onClick={() => select(blocked)}>
                        PID {format(blocked.pid)}
                        <small>{format(blocked.state)}</small>
                      </button>
                    ) : (
                      <span>Backend {format(edge.blockedPid)}</span>
                    )}
                  </div>
                );
              })}
              {!rows(data.blockingEdges).length ? (
                <p className="empty">
                  No blocking relationships in this sample.
                </p>
              ) : null}
            </div>
          </Panel>
          <div className={selectedKey ? "database-evidence-layout" : ""}>
            <Panel
              title="Sessions"
              extra={<span className="chip">Sanitized · at most 100</span>}
            >
              <EvidenceTable
                title="Sessions"
                data={filterRows(data.sessions, filter)}
                columns={[
                  "pid",
                  "role",
                  "backendType",
                  "state",
                  "waitEventType",
                  "waitEvent",
                  "transactionAgeSeconds",
                  "queryAgeSeconds",
                  "stateAgeSeconds",
                  "backendStart",
                ]}
                select={select}
                selected={selectedKey}
              />
              <p className="note">
                Backend identity includes its start time to distinguish reused
                PIDs. Query text and client details are never displayed.
              </p>
            </Panel>
            {selectedKey ? (
              <aside
                className="panel db-inspector"
                aria-label="Selected database session"
                data-inspector
                onKeyDown={inspectorKeyDown}
              >
                <div className="panel-head">
                  <h2 ref={inspectorHeading} tabIndex={-1}>
                    Session evidence
                  </h2>
                  <button
                    className="quiet"
                    aria-label="Close database session"
                    onClick={closeInspector}
                  >
                    <X size={15} />
                  </button>
                </div>
                {selected ? (
                  <DataContent
                    data={selected}
                    title="Selected database session"
                  />
                ) : (
                  <Notice>
                    The selected backend is outside this current bounded sample.
                    It may have finished.
                  </Notice>
                )}
              </aside>
            ) : null}
          </div>
          <Panel title="Locks">
            <DataTable
              data={filterRows(data.locks, filter)}
              name="Database locks"
              columns={[
                "pid",
                "backendStart",
                "lockType",
                "mode",
                "granted",
                "relationKey",
                "waitStartedAt",
              ]}
            />
          </Panel>
          {data.truncated ? (
            <Notice>
              Activity evidence was truncated at the collection bound. Counts
              describe the source sample, not an exhaustive list.
            </Notice>
          ) : null}
          <History
            defaultEntity="databaseActivity"
            allowedEntities={["databaseActivity"]}
            title="Activity / sampled pressure"
          />
        </>
      ) : null}
    </>
  );
}
type EvidenceQuery = {
  isPending: boolean;
  isError: boolean;
  error: Error | null;
  data: unknown;
};
function ObservationResult({
  query,
  title,
  children,
}: {
  query: EvidenceQuery;
  title: string;
  children?: (data: RecordData) => React.ReactNode;
}) {
  return query.isPending ? (
    <Panel title={title}>
      <Notice>Loading {title.toLowerCase()}…</Notice>
    </Panel>
  ) : query.isError ? (
    <Panel title={title}>
      <Notice alert>{query.error?.message}</Notice>
    </Panel>
  ) : (
    <Observation value={query.data} title={title}>
      {children}
    </Observation>
  );
}
function Storage({
  data,
  filter,
  volumes,
  exporter,
}: {
  data: RecordData;
  filter: string;
  volumes: EvidenceQuery;
  exporter: EvidenceQuery;
}) {
  const [params, setParams] = useSearchParams();
  const storage = record(data.storage);
  const coverage = record(storage.coverage);
  const capabilities = record(data.capabilities);
  const key = params.get("dbRelation") ?? "";
  const tables = rows(storage.tables ?? data.tables);
  const indexes = rows(storage.indexes);
  const selected = [...tables, ...indexes].find((row) => row.key === key);
  const {
    heading: inspectorHeading,
    close: closeInspector,
    onKeyDown: inspectorKeyDown,
  } = useInspector(key, "#db-tab-storage", () => {
    const next = new URLSearchParams(params);
    next.delete("dbRelation");
    setParams(next);
  });
  function select(row: RecordData) {
    const next = new URLSearchParams(params);
    next.set("dbRelation", String(row.key));
    setParams(next);
  }
  return (
    <>
      <Capability
        value={storage}
        fallback={capabilities.status}
        name="Storage"
      />
      <div className="database-grid">
        <ObservationResult
          query={volumes}
          title="Persistent volumes / capacity"
        >
          {(payload) => (
            <>
              <p className="note">
                Allocated capacity is separate from bytes used and PostgreSQL
                logical size.
              </p>
              <DataTable
                data={payload.volumes}
                name="Database persistent volumes"
                columns={[
                  "name",
                  "namespace",
                  "phase",
                  "storageClass",
                  "capacityBytes",
                  "requestedBytes",
                ]}
              />
            </>
          )}
        </ObservationResult>
        <ObservationResult
          query={exporter}
          title="Local exporter / storage evidence"
        >
          {(payload) => (
            <>
              <DataContent
                data={payload.storage}
                title="Storage source capabilities"
              />
              <DataTable
                data={payload.metrics}
                name="Allowlisted storage metrics"
                columns={["name", "pod", "value", "sampledAt"]}
              />
            </>
          )}
        </ObservationResult>
      </div>
      <RankedRelations data={storage.topRelations} />
      <div className="storage-coverage">
        <span>
          Tables {format(coverage.tablesReturned)} /{" "}
          {format(coverage.tablesTotal)}
        </span>
        <span>
          Indexes {format(coverage.indexesReturned)} /{" "}
          {format(coverage.indexesTotal)}
        </span>
        {coverage.truncated ? <Badge status="partial" /> : null}
      </div>
      <div className={key ? "database-evidence-layout" : ""}>
        <Panel
          title="Relations / logical storage"
          extra={<DetailLink kind="tables">Browse all tables</DetailLink>}
        >
          <EvidenceTable
            data={filterRows(storage.tables ?? data.tables, filter)}
            title="Relations"
            columns={[
              "relname",
              "schemaname",
              "totalBytes",
              "tableBytes",
              "indexBytes",
              "toastBytes",
              "estimatedLiveRows",
              "estimatedDeadRows",
              "sequentialScans",
              "indexScans",
            ]}
            select={select}
            selected={key}
          />
        </Panel>
        {key ? (
          <aside
            className="panel db-inspector"
            aria-label="Selected database relation"
            data-inspector
            onKeyDown={inspectorKeyDown}
          >
            <div className="panel-head">
              <h2 ref={inspectorHeading} tabIndex={-1}>
                Relation evidence
              </h2>
              <button
                className="quiet"
                aria-label="Close database relation"
                onClick={closeInspector}
              >
                <X size={15} />
              </button>
            </div>
            {selected ? (
              <>
                <DataContent data={selected} title="Selected relation" />
                <h3>Related indexes</h3>
                <DataTable
                  data={indexes.filter(
                    (index) => index.tableKey === selected.key,
                  )}
                  name="Indexes for selected relation"
                />
              </>
            ) : (
              <Notice>
                The selected relation is outside the retained bounded sample.
              </Notice>
            )}
          </aside>
        ) : null}
      </div>
      <Panel
        title="Indexes"
        extra={<DetailLink kind="indexes">Browse all indexes</DetailLink>}
      >
        <EvidenceTable
          data={filterRows(storage.indexes, filter)}
          title="Indexes"
          columns={[
            "indexrelname",
            "relname",
            "bytes",
            "scans",
            "tuplesRead",
            "tuplesFetched",
            "valid",
            "ready",
            "unique",
            "primary",
          ]}
          select={select}
          selected={key}
        />
      </Panel>
      <History
        defaultEntity="database"
        allowedEntities={["database"]}
        title={
          key
            ? "Selected relation / retained history"
            : "Database / retained history"
        }
        relationKey={key || undefined}
      />
    </>
  );
}
function RankedRelations({ data }: { data: unknown }) {
  const groups = ["table", "index"];
  return (
    <div className="database-grid">
      {groups.map((kind) => {
        const items = rows(data)
          .filter((row) => row.kind === kind && numeric(row.bytes) !== null)
          .sort((a, b) => Number(b.bytes) - Number(a.bytes));
        const maximum = Math.max(1, ...items.map((row) => Number(row.bytes)));
        return (
          <Panel key={kind} title={`${label(kind)} / largest observed`}>
            <p className="note">
              {kind === "table"
                ? "Table totals include indexes and TOAST. These overlapping totals are not summed into database usage."
                : "Index bytes are ranked separately from table totals."}{" "}
              Bars compare this bounded sample only.
            </p>
            <div className="ranked-relations">
              {items.slice(0, 10).map((row) => (
                <div key={String(row.key)}>
                  <span title={String(row.key)}>{format(row.key)}</span>
                  <strong>{format(row.bytes, "bytes")}</strong>
                  <i
                    style={{ width: `${(Number(row.bytes) / maximum) * 100}%` }}
                  />
                </div>
              ))}
              {!items.length ? (
                <p className="empty">No retained ranked {kind} evidence.</p>
              ) : null}
            </div>
          </Panel>
        );
      })}
    </div>
  );
}
function Maintenance({ data, filter }: { data: RecordData; filter: string }) {
  const maintenance = record(data.maintenance);
  const capabilities = record(data.capabilities);
  const available =
    maintenance.status !== "unsupported" &&
    maintenance.status !== "unavailable" &&
    capabilities.status !== "unsupported";
  return (
    <>
      <Capability
        value={maintenance}
        fallback={capabilities.status}
        name="Maintenance"
      />
      <div className="database-metrics">
        <Metric
          title="DATABASE XID AGE"
          value={maintenance.databaseXidAge}
          hint="Observed transaction-ID age"
        />
        <Metric
          title="FREEZE MAX AGE"
          value={maintenance.autovacuumFreezeMaxAge}
          hint="Configured threshold; no maintenance actions are exposed"
        />
      </div>
      {available ? (
        <>
          <Panel title="Vacuum progress">
            <DataTable
              data={filterRows(maintenance.vacuumProgress, filter)}
              name="Vacuum progress"
              columns={[
                "pid",
                "backendStart",
                "key",
                "phase",
                "heapBlocksTotal",
                "heapBlocksScanned",
                "heapBlocksVacuumed",
                "indexVacuumCount",
                "deadTuples",
                "maxDeadTuples",
              ]}
            />
          </Panel>
          <Panel title="Analyze progress">
            <DataTable
              data={filterRows(maintenance.analyzeProgress, filter)}
              name="Analyze progress"
              columns={[
                "pid",
                "backendStart",
                "key",
                "phase",
                "sampleBlocksTotal",
                "sampleBlocksScanned",
                "extendedStatsTotal",
                "extendedStatsComputed",
                "childTablesTotal",
                "childTablesDone",
              ]}
            />
          </Panel>
          <Panel title="Table maintenance evidence">
            <DataTable
              data={filterRows(maintenance.tables, filter)}
              name="Table maintenance"
              columns={[
                "relname",
                "schemaname",
                "estimatedLiveRows",
                "estimatedDeadRows",
                "modifiedSinceAnalyze",
                "insertsSinceVacuum",
                "lastVacuum",
                "lastAutovacuum",
                "lastAnalyze",
                "lastAutoanalyze",
                "vacuumCount",
                "autovacuumCount",
                "xidAge",
              ]}
            />
          </Panel>
        </>
      ) : null}
      {maintenance.truncated ? (
        <Notice>
          Maintenance diagnostics were truncated at the collection bound.
        </Notice>
      ) : null}
    </>
  );
}
function Durability({
  data,
  filter,
  exporter,
  backups,
}: {
  data: RecordData;
  filter: string;
  exporter: EvidenceQuery;
  backups: EvidenceQuery;
}) {
  const durability = record(data.durability);
  const capabilities = record(data.capabilities);
  const available =
    durability.status !== "unsupported" &&
    durability.status !== "unavailable" &&
    capabilities.status !== "unsupported";
  return (
    <>
      <Capability
        value={durability}
        fallback={capabilities.status}
        name="Durability"
      />
      <div className="database-grid">
        <Panel title="WAL / cluster counters">
          <div className="panel-symbol">
            <LockKeyhole size={19} aria-hidden="true" />
          </div>
          <DataContent data={durability.wal} title="WAL evidence" />
          <p className="note">
            Write and sync timing depend on the local timing capability.
            Disabled timing remains unknown.
          </p>
        </Panel>
        <Panel title="Archive / cluster evidence">
          <div className="panel-symbol">
            <ShieldCheck size={19} aria-hidden="true" />
          </div>
          <DataContent
            data={durability.archiver}
            title="Archive / cluster evidence"
          />
        </Panel>
      </div>
      {available ? (
        <>
          <Panel title="Replication / cluster backends">
            <DataTable
              data={filterRows(durability.replication, filter)}
              name="Replication / cluster backends"
              columns={[
                "pid",
                "backendStart",
                "state",
                "syncState",
                "sentLsn",
                "writeLsn",
                "flushLsn",
                "replayLsn",
                "writeLagSeconds",
                "flushLagSeconds",
                "replayLagSeconds",
              ]}
            />
          </Panel>
          <Panel title="Replication slots">
            <DataTable
              data={durability.replicationSlots}
              name="Replication slot evidence"
              columns={[
                "slotType",
                "active",
                "restartLsn",
                "confirmedFlushLsn",
                "walStatus",
                "safeWalBytes",
              ]}
            />
          </Panel>
        </>
      ) : null}
      <div className="database-grid">
        <ObservationResult
          query={backups}
          title="Backups / schedules and outcomes"
        >
          {(payload) => (
            <DataTable
              data={payload.items}
              name="Database backups"
              columns={[
                "name",
                "namespace",
                "kind",
                "cluster",
                "phase",
                "schedule",
                "lastScheduledAt",
                "startedAt",
                "stoppedAt",
              ]}
            />
          )}
        </ObservationResult>
        <ObservationResult
          query={exporter}
          title="CNPG exporter / WAL and archive"
        />
      </div>
      {durability.truncated ? (
        <Notice>
          Durability diagnostics were truncated at the collection bound.
        </Notice>
      ) : null}
    </>
  );
}

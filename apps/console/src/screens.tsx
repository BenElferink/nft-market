import { useEffect, useRef } from "react";
import { useQueries, useQuery } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router";
import { ArrowUpRight, Search, X } from "lucide-react";
import { get, request, type ResponseFor } from "./api";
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
} from "./components";
import {
  age,
  format,
  label,
  numeric,
  record,
  rows,
  time,
  type RecordData,
} from "./format";
import { History } from "./history";

const definitions = {
  overview: {
    title: "System overview",
    eyebrow: "OBSERVE / UNDERSTAND",
    description:
      "A shared view of infrastructure, chain progress, and the evidence behind them.",
  },
  infrastructure: {
    title: "Infrastructure",
    eyebrow: "RESOURCES / OWNERS",
    description:
      "Workloads, containers, storage, and the resources they actually use.",
  },
  indexers: {
    title: "Indexer observatory",
    eyebrow: "COVERAGE / FLOW",
    description:
      "Follow ledger coverage, projection work, leases, and queue pressure.",
  },
  database: {
    title: "Database & storage",
    eyebrow: "PERSISTENCE / CAPACITY",
    description:
      "PostgreSQL activity, logical storage, WAL evidence, and backup state.",
  },
  failures: {
    title: "Failures & evidence",
    eyebrow: "ATTENTION / DIAGNOSIS",
    description: "Inspect unresolved work and its source evidence.",
  },
  sources: {
    title: "Sources & coverage",
    eyebrow: "PROVENANCE / FRESHNESS",
    description:
      "Know what was collected, when it last succeeded, and where coverage ends.",
  },
} as const;
type ScreenName = keyof typeof definitions;
export function Screen({ name }: { name: ScreenName }) {
  const [params, setParams] = useSearchParams();
  const filter = params.get("q") ?? "";
  const path = `/api/v1/${name}` as const;
  const failureCursor =
    name === "failures" ? (params.get("failureCursor") ?? "") : "";
  const query = useQuery({
    queryKey: ["screen", name, failureCursor],
    queryFn: ({ signal }) =>
      get(
        path,
        signal,
        name === "failures"
          ? new URLSearchParams({
              limit: "50",
              ...(failureCursor ? { cursor: failureCursor } : {}),
            })
          : undefined,
      ),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const page = definitions[name];
  const response = record(query.data);
  const body = record(response.data);
  const source = Object.keys(body).length ? body : response;
  function setFilter(value: string) {
    const next = new URLSearchParams(params);
    if (value) next.set("q", value);
    else next.delete("q");
    setParams(next, { replace: true });
  }
  return (
    <>
      <div className="page-heading">
        <div>
          <div className="eyebrow">{page.eyebrow}</div>
          <h1>{page.title}</h1>
          <p>{page.description}</p>
        </div>
        <div className="page-fresh">
          <span className="dot" />{" "}
          {query.isFetching
            ? "Collecting view…"
            : query.data
              ? `${response.sampledAt ? `Sampled ${age(response.sampledAt)}` : "Source evidence loaded"}`
              : "Awaiting source"}
          <small>Visible-tab refresh · 15s</small>
        </div>
      </div>
      {query.isPending ? <Notice>Loading source evidence…</Notice> : null}
      {query.isError ? (
        <Notice alert>
          {query.error.message}
          {query.data ? (
            <small>
              Previously loaded evidence remains below. Its source timestamps
              have not advanced.
            </small>
          ) : null}
        </Notice>
      ) : null}
      {query.data || name === "failures" ? (
        <>
          <div className="screen-toolbar">
            <label className="search">
              <Search size={14} aria-hidden="true" />
              <span className="sr-only">Filter {page.title}</span>
              <input
                type="search"
                value={filter}
                onChange={(event) => setFilter(event.target.value)}
                placeholder="Filter visible records…"
              />
            </label>
            {response.status ? (
              <Freshness observation={response} compact />
            ) : (
              <span className="chip">
                Stored source evidence · health shown per section
              </span>
            )}
          </div>
          <div
            className={
              params.has("detail")
                ? "content-layout with-detail"
                : "content-layout"
            }
          >
            <div className="screen-content">
              {name === "overview" ? (
                <Overview data={source} filter={filter} />
              ) : name === "infrastructure" ? (
                <Infrastructure observation={response} filter={filter} />
              ) : name === "indexers" ? (
                <Indexers observation={response} filter={filter} />
              ) : name === "database" ? (
                <DatabaseScreen
                  data={source}
                  observation={response}
                  filter={filter}
                />
              ) : name === "failures" ? (
                <Failures observation={response} filter={filter} />
              ) : (
                <Sources data={query.data} filter={filter} />
              )}
            </div>
            {params.has("detail") ? <DetailPanel /> : null}
          </div>
        </>
      ) : null}
    </>
  );
}
export function workloadTotals(data: RecordData) {
  const pods = rows(data.pods);
  const activePods = pods.filter(
    (pod) => pod.phase !== "Succeeded" && pod.phase !== "Failed",
  );
  const containers = activePods.flatMap((pod) => rows(pod.containers));
  const completeInventory =
    Array.isArray(data.pods) &&
    activePods.every(
      (pod) => Array.isArray(pod.containers) && pod.containers.length > 0,
    );
  const result: RecordData = {};
  for (const key of [
    "cpuCores",
    "memoryBytes",
    "cpuRequestCores",
    "cpuLimitCores",
    "memoryRequestBytes",
    "memoryLimitBytes",
  ]) {
    const values = containers.map((container) => numeric(container[key]));
    result[key] =
      completeInventory && values.every((value) => value !== null)
        ? values.reduce<number>((sum, value) => sum + (value ?? 0), 0)
        : null;
  }
  result.pods = Array.isArray(data.pods) ? pods.length : null;
  result.readyPods = Array.isArray(data.pods)
    ? pods.filter((pod) => pod.ready === true).length
    : null;
  return result;
}
function section(data: RecordData, ...keys: string[]) {
  for (const key of keys) if (data[key]) return data[key];
  return null;
}
function firstChain(data: unknown) {
  const values = rows(data);
  return values.find((row) => row.chain === "cardano") ?? values[0] ?? {};
}
function sumField(data: unknown, key: string): number | null {
  if (!Array.isArray(data)) return null;
  const values = rows(data).map((row) => numeric(row[key]));
  return values.every((value) => value !== null)
    ? values.reduce<number>((sum, value) => sum + (value ?? 0), 0)
    : null;
}
function acceptedSlot(data: RecordData) {
  return (
    numeric(data.historyAcceptedSlot) ?? numeric(firstChain(data.history).slot)
  );
}
function coveredSlot(data: RecordData) {
  return (
    numeric(data.historyCoveredSlot) ??
    numeric(firstChain(data.history).covered_slot)
  );
}
function queueOldest(data: RecordData) {
  const values = rows(data.queues)
    .map((row) => numeric(row.oldestReadyAgeSeconds))
    .filter((value): value is number => value !== null);
  return values.length ? Math.max(...values) : null;
}
function duration(seconds: number | null) {
  return seconds === null
    ? "Unknown"
    : seconds < 60
      ? `${Math.floor(seconds)}s`
      : seconds < 3600
        ? `${Math.floor(seconds / 60)}m`
        : `${Math.floor(seconds / 3600)}h ${Math.floor((seconds % 3600) / 60)}m`;
}
function Coverage({ value }: { value: unknown }) {
  const o = record(value);
  return (
    <small className="metric-coverage">
      <Badge status={o.status} /> · {format(o.source)} · {age(o.lastSuccessAt)}
    </small>
  );
}
function Workloads({ data, filter }: { data: RecordData; filter: string }) {
  if (!Array.isArray(data.workloads))
    return (
      <p className="empty">Workload inventory is unavailable in this sample.</p>
    );
  const workloads = rows(data.workloads);
  const namespaces = [
    ...new Set(
      workloads.map((row) => String(row.namespace ?? "Unknown namespace")),
    ),
  ].sort();
  return namespaces.length ? (
    <>
      {namespaces.map((namespace) => (
        <section className="namespace-group" key={namespace}>
          <h3>
            <span className="eyebrow">NAMESPACE</span> {namespace}
          </h3>
          <DataTable
            data={workloads.filter((row) => row.namespace === namespace)}
            name={`${namespace} workloads`}
            kind="workloads"
            filter={filter}
            columns={[
              "name",
              "kind",
              "pods",
              "ready",
              "cpuCores",
              "cpuRequestCores",
              "memoryBytes",
              "memoryRequestBytes",
            ]}
          />
        </section>
      ))}
    </>
  ) : (
    <p className="empty">No workloads observed in the configured namespaces.</p>
  );
}
function Overview({ data, filter }: { data: RecordData; filter: string }) {
  const infra = record(section(data, "kubernetes", "infrastructure"));
  const pipeline = record(section(data, "pipeline", "indexers"));
  const infraData = record(infra.data);
  const pipelineData = record(pipeline.data);
  const totals = workloadTotals(infraData);
  const observations = Object.entries(data).filter(
    ([, value]) => record(value).status !== undefined,
  );
  const oldest = queueOldest(pipelineData);
  const parked = sumField(pipelineData.queues, "parkedFailures");
  const ready = sumField(pipelineData.queues, "ready");
  const sourceIssues = observations.filter(
    ([, value]) => record(value).status !== "ok",
  );
  const stage = [
    {
      name: "Ledger tip",
      value: pipelineData.tipSlot,
      hint: format(pipelineData.tipStatus),
      link: "/indexers",
    },
    {
      name: "Stable target",
      value: pipelineData.stableTargetSlot,
      hint: `Stability · ${format(pipelineData.stabilitySlots)} slots`,
      link: "/indexers",
    },
    {
      name: "Accepted history",
      value: acceptedSlot(pipelineData),
      hint: `Covered through · ${format(coveredSlot(pipelineData))}`,
      link: "/indexers",
    },
    {
      name: "Projection / catalog",
      value: numeric(firstChain(pipelineData.repair).slot),
      hint: `${format(sumField(pipelineData.catalog, "incomplete"))} incomplete policies`,
      link: "/indexers?detail=policies",
    },
    {
      name: "Market venues",
      value: sumField(
        Array.isArray(pipelineData.windows)
          ? rows(pipelineData.windows).filter((row) =>
              String(row.pipeline).includes("market"),
            )
          : undefined,
        "pending",
      ),
      hint: "Pending market window items",
      link: "/indexers?detail=venues",
    },
  ];
  return (
    <>
      <div className="metrics">
        <Metric
          title="CPU / requested"
          value={totals.cpuCores}
          field="cpuCores"
          hint={
            <>
              {format(totals.cpuRequestCores, "cpuCores")} requested · active
              containers
              <Coverage value={infra} />
            </>
          }
        />
        <Metric
          title="Memory / requested"
          value={totals.memoryBytes}
          field="memoryBytes"
          hint={
            <>
              {format(totals.memoryRequestBytes, "memoryBytes")} requested ·
              active containers
              <Coverage value={infra} />
            </>
          }
        />
        <Metric
          title="History / stable target lag"
          value={pipelineData.historyLagSlots}
          hint={
            <>
              slots behind · target {format(pipelineData.stableTargetSlot)}
              <Coverage value={pipeline} />
            </>
          }
        />
      </div>
      <div className="columns">
        <History defaultEntity="kubernetes" />
        <Panel
          title="Attention / evidence"
          number="02"
          extra={
            <Link className="text-link" to="/failures">
              Failures <ArrowUpRight size={12} />
            </Link>
          }
        >
          <Link to="/indexers" className="attention">
            <div>
              <strong>Oldest ready work</strong>
              <small>
                {duration(oldest)} · {format(ready)} ready items
              </small>
              <small>
                Pipeline last success · {age(pipeline.lastSuccessAt)}
              </small>
            </div>
            <ArrowUpRight size={13} />
          </Link>
          <Link to="/failures" className="attention">
            <div>
              <strong>Parked queue failures</strong>
              <small>{format(parked)} unresolved parked failures</small>
              <small>
                Pipeline last success · {age(pipeline.lastSuccessAt)}
              </small>
            </div>
            <ArrowUpRight size={13} />
          </Link>
          {sourceIssues.map(([key, value]) => (
            <Link to="/sources" className="attention" key={key}>
              <div>
                <strong>{label(key)} source</strong>
                <small>{format(record(value).reason)}</small>
                <small>Last success · {age(record(value).lastSuccessAt)}</small>
              </div>
              <Badge status={record(value).status} />
            </Link>
          ))}
          <p className="note">
            Collection health and backlog are separate signals. Follow the
            evidence and its last successful sample.
          </p>
        </Panel>
      </div>
      <Panel
        title="Work in motion"
        number="03"
        extra={<Coverage value={pipeline} />}
      >
        <div className="flow">
          {stage.map((item) => (
            <Link to={item.link} key={item.name}>
              <span className="eyebrow">{item.name}</span>
              <strong>{format(item.value)}</strong>
              <small>{item.hint}</small>
              <ArrowUpRight size={13} aria-hidden="true" />
            </Link>
          ))}
        </div>
      </Panel>
      <Observation value={infra} title="Workloads / namespaces">
        {(payload) => <Workloads data={payload} filter={filter} />}
      </Observation>
    </>
  );
}
function Infrastructure({
  observation,
  filter,
}: {
  observation: unknown;
  filter: string;
}) {
  const payload = record(record(observation).data);
  const totals = workloadTotals(payload);
  const containers = rows(payload.pods).flatMap((pod) =>
    rows(pod.containers).map((container) => ({
      pod: pod.name,
      namespace: pod.namespace,
      owner: `${pod.ownerKind ?? "Unknown"}/${pod.ownerName ?? "Unknown"}`,
      ...container,
    })),
  );
  return (
    <>
      <div className="metrics">
        <Metric
          title="CPU / requested"
          value={totals.cpuCores}
          field="cpuCores"
          hint={
            <>
              {format(totals.cpuRequestCores, "cpuCores")} requested · active
              containers
              <Coverage value={observation} />
            </>
          }
        />
        <Metric
          title="Memory / requested"
          value={totals.memoryBytes}
          field="memoryBytes"
          hint={
            <>
              {format(totals.memoryRequestBytes, "memoryBytes")} requested ·
              active containers
              <Coverage value={observation} />
            </>
          }
        />
        <Metric
          title="Ready / pods"
          value={totals.readyPods}
          hint={
            <>
              {format(totals.pods)} observed pods · full inventory
              <Coverage value={observation} />
            </>
          }
        />
      </div>
      <History defaultEntity="kubernetes" />
      <Observation value={observation} title="Workloads & owners">
        {(data) => (
          <>
            <Workloads data={data} filter={filter} />
            <div className="data-section">
              <h3>Containers / usage & restarts</h3>
              <DataTable
                data={containers}
                name="Container resources and restarts"
                filter={filter}
                columns={[
                  "name",
                  "pod",
                  "namespace",
                  "owner",
                  "ready",
                  "restarts",
                  "reason",
                  "cpuCores",
                  "memoryBytes",
                  "image",
                ]}
              />
            </div>
            <div className="data-section">
              <h3>Pods / placement & state</h3>
              <DataTable
                data={data.pods}
                name="Pods and containers"
                filter={filter}
                columns={[
                  "name",
                  "namespace",
                  "ownerKind",
                  "ownerName",
                  "nodeName",
                  "phase",
                  "ready",
                  "restarts",
                  "reason",
                  "containers",
                ]}
              />
            </div>
            <div className="data-section">
              <h3>Persistent volume claims</h3>
              <DataTable
                data={data.pvcs}
                name="Persistent volume claims"
                filter={filter}
                columns={[
                  "name",
                  "namespace",
                  "phase",
                  "storageClass",
                  "capacityBytes",
                  "requestedBytes",
                ]}
              />
            </div>
            <div className="data-section">
              <h3>
                Node capacity <Badge status={data.nodesStatus} />
              </h3>
              <DataTable
                data={data.nodes}
                name="Node capacity"
                filter={filter}
                columns={[
                  "name",
                  "cpuCores",
                  "cpuCapacityCores",
                  "cpuAllocatableCores",
                  "memoryBytes",
                  "memoryCapacityBytes",
                  "memoryAllocatableBytes",
                  "conditions",
                ]}
              />
            </div>
            <div className="data-section">
              <h3>Kubernetes events</h3>
              <p className="note">
                Bounded event evidence · {format(data.eventsOmitted)} events
                omitted from this sample.
              </p>
              <DataTable
                data={data.events}
                name="Kubernetes events"
                filter={filter}
                columns={[
                  "name",
                  "namespace",
                  "type",
                  "reason",
                  "count",
                  "lastTimestamp",
                ]}
              />
            </div>
          </>
        )}
      </Observation>
    </>
  );
}
function Indexers({
  observation,
  filter,
}: {
  observation: unknown;
  filter: string;
}) {
  const data = record(record(observation).data);
  const oldest = queueOldest(data);
  return (
    <>
      <div className="metrics">
        <Metric
          title="History / covered through"
          value={coveredSlot(data)}
          hint={
            <>
              Stable target · {format(data.stableTargetSlot)}
              <Coverage value={observation} />
            </>
          }
        />
        <Metric
          title="History / lag in slots"
          value={data.historyLagSlots}
          hint={
            <>
              Chain lag · {format(data.chainLagSlots)} slots
              <Coverage value={observation} />
            </>
          }
        />
        <Metric
          title="Ready / backlog"
          value={sumField(data.queues, "ready")}
          hint={
            <>
              Oldest ready · {duration(oldest)}
              <Coverage value={observation} />
            </>
          }
        />
      </div>
      <History defaultEntity="pipeline" />
      <Observation value={observation} title="Pipeline evidence">
        {(payload) => (
          <>
            <section className="data-section">
              <h3>Coverage / accepted progress</h3>
              <p className="note">
                Covered slot is the verified coverage boundary. Accepted slot
                records the cursor; it does not independently prove complete
                coverage.
              </p>
              <DataTable
                data={payload.history}
                name="Accepted history coverage"
                filter={filter}
                columns={[
                  "chain",
                  "covered_slot",
                  "slot",
                  "height",
                  "started_at",
                  "updated_at",
                ]}
              />
              <DataTable
                data={payload.cursors}
                name="Chain cursor"
                filter={filter}
                columns={["chain", "slot", "height", "updated_at"]}
              />
            </section>
            <section className="data-section">
              <h3>Projection / metadata repair</h3>
              <DataTable
                data={payload.repair}
                name="Metadata repair"
                filter={filter}
                columns={[
                  "chain",
                  "state",
                  "slot",
                  "target_slot",
                  "height",
                  "target_height",
                  "updated_at",
                  "completed_at",
                ]}
              />
            </section>
            <section className="data-section">
              <h3>Catalog completeness</h3>
              <DataTable
                data={payload.catalog}
                name="Catalog completeness"
                filter={filter}
                columns={[
                  "chain",
                  "policies",
                  "complete",
                  "incomplete",
                  "retryable_errors",
                  "parked",
                ]}
              />
              <div className="detail-links">
                <DetailLink kind="policies">Browse policies</DetailLink>
              </div>
            </section>
            <section className="data-section">
              <h3>Queues / pressure & age</h3>
              <p className="note">
                Ready, leased, delayed, and exhausted are exclusive states.
                Waiting datum is a subset; failure counts are separate.
              </p>
              <DataTable
                data={payload.queues}
                name="Queue backlog states"
                filter={filter}
                columns={[
                  "queue",
                  "ready",
                  "leased",
                  "delayed",
                  "exhausted",
                  "waitingDatum",
                  "oldestReadyAgeSeconds",
                  "oldestReadyAt",
                  "retryableFailures",
                  "parkedFailures",
                ]}
              />
            </section>
            <section className="data-section">
              <h3>Policy shards / leases</h3>
              <div className="shards">
                {rows(payload.shards)
                  .filter(
                    (row) =>
                      !filter ||
                      JSON.stringify(row)
                        .toLowerCase()
                        .includes(filter.toLowerCase()),
                  )
                  .map((shard, index) => {
                    const until = numeric(shard.lease_until);
                    const policy =
                      typeof shard.current_policy === "string"
                        ? shard.current_policy
                        : "";
                    return (
                      <article key={`${shard.chain}-${shard.shard}-${index}`}>
                        <div className="section-heading">
                          <strong>Shard {format(shard.shard)}</strong>
                          <Badge
                            status={
                              until !== null && until > Date.now()
                                ? "ok"
                                : "stale"
                            }
                          />
                        </div>
                        <small>Current policy</small>
                        {policy ? (
                          <DetailLink kind="policies" entity={policy}>
                            {policy}
                          </DetailLink>
                        ) : (
                          <p className="empty">No current policy observed</p>
                        )}
                        <small>
                          Lease until ·{" "}
                          {until !== null && until > 0
                            ? new Date(until).toLocaleString()
                            : "Unknown"}
                        </small>
                        {policy ? (
                          <div className="detail-links">
                            <DetailLink kind="windows" entity={policy}>
                              Work windows
                            </DetailLink>
                            <DetailLink kind="failures" entity={policy}>
                              Failures
                            </DetailLink>
                          </div>
                        ) : null}
                      </article>
                    );
                  })}
              </div>
            </section>
            <section className="data-section">
              <div className="section-heading">
                <h3>Windows / pending work</h3>
                <DetailLink kind="windows">Browse windows</DetailLink>
              </div>
              <DataTable
                data={payload.windows}
                name="Pending windows"
                filter={filter}
                columns={["pipeline", "active", "pending"]}
              />
            </section>
            <section className="data-section">
              <h3>Unresolved indexing failures</h3>
              <DataTable
                data={payload.failures}
                name="Unresolved failures"
                filter={filter}
                columns={["pipeline", "unresolved", "retryable"]}
              />
            </section>
            <div className="detail-links">
              <DetailLink kind="venues">Venue details</DetailLink>
              <DetailLink kind="resync">Resync evidence</DetailLink>
              <DetailLink kind="failures">Failure evidence</DetailLink>
            </div>
          </>
        )}
      </Observation>
    </>
  );
}
function DatabaseScreen({
  data,
  observation,
  filter,
}: {
  data: RecordData;
  observation: unknown;
  filter: string;
}) {
  const sourceNames = ["exporter", "backups", "infrastructure"] as const;
  const extra = useQueries({
    queries: sourceNames.map((name) => ({
      queryKey: ["database-source", name],
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        get(`/api/v1/${name}`, signal),
      refetchInterval: 15_000,
      refetchIntervalInBackground: false,
    })),
  });
  const database = section(data, "database") ?? observation;
  const payload = record(record(database).data);
  return (
    <>
      <div className="metrics">
        <Metric
          title="Database / logical size"
          value={payload.logicalBytes}
          field="logicalBytes"
          hint={
            <>
              Logical size differs from filesystem usage
              <Coverage value={database} />
            </>
          }
        />
        <Metric
          title="Connections"
          value={payload.connections}
          hint={
            <>
              Current PostgreSQL sessions
              <Coverage value={database} />
            </>
          }
        />
        <Metric
          title="Filesystem / usage"
          value={null}
          hint="No supported local source"
        />
      </div>
      <History defaultEntity="database" />
      <Observation value={database} title="PostgreSQL statistics" />
      <div className="detail-links">
        <DetailLink kind="tables">Browse table statistics</DetailLink>
      </div>
      {sourceNames.map((key, index) =>
        extra[index].isPending ? (
          <Notice key={key}>Loading {key} evidence…</Notice>
        ) : extra[index].isError ? (
          <Notice key={key} alert>
            {label(key)}: {extra[index].error?.message}
          </Notice>
        ) : (
          <Observation
            key={key}
            value={extra[index].data ?? data[key]}
            title={
              key === "exporter"
                ? "CNPG exporter / WAL & archive"
                : key === "backups"
                  ? "Backups / schedules & outcomes"
                  : "Persistent storage / PVC capacity"
            }
          >
            {(payload) =>
              key === "infrastructure" ? (
                <>
                  <p className="note">
                    PVC capacity is separate from database logical size and
                    filesystem usage.
                  </p>
                  <DataTable
                    data={payload.pvcs}
                    name="Database persistent storage"
                    filter={filter}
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
              ) : (
                <DataContent
                  data={payload}
                  title={label(key)}
                  filter={filter}
                />
              )
            }
          </Observation>
        ),
      )}
    </>
  );
}
function Failures({
  observation,
  filter,
}: {
  observation: unknown;
  filter: string;
}) {
  const [params, setParams] = useSearchParams();
  const infra = useQuery({
    queryKey: ["failure-infrastructure"],
    queryFn: ({ signal }) => get("/api/v1/infrastructure", signal),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const result = record(observation);
  const next = typeof result.nextCursor === "string" ? result.nextCursor : null;
  const cursor = params.get("failureCursor") ?? "";
  function page(nextCursor: string | null) {
    const updated = new URLSearchParams(params);
    if (nextCursor) updated.set("failureCursor", nextCursor);
    else updated.delete("failureCursor");
    setParams(updated);
  }
  return (
    <>
      <Panel title="Unresolved failures">
        <DataTable
          data={result.items ?? record(result.data).failures}
          name="Unresolved failures"
          filter={filter}
          kind="failures"
          columns={[
            "source",
            "queue",
            "parked",
            "reason",
            "pipeline",
            "entity_key",
            "retryable",
            "attempts",
            "first_failed_at",
            "last_failed_at",
            "parked_at",
          ]}
        />
        <div className="pagination">
          {cursor ? (
            <button onClick={() => page(null)}>First failure page</button>
          ) : null}
          {next ? (
            <button onClick={() => page(next)}>
              Next failure page <ArrowUpRight size={12} aria-hidden="true" />
            </button>
          ) : (
            <small>End of available failure records</small>
          )}
        </div>
        <div className="detail-links">
          <DetailLink kind="failures">
            Browse selected failure evidence
          </DetailLink>
          <DetailLink kind="windows">Related work windows</DetailLink>
        </div>
      </Panel>
      {infra.isPending ? (
        <Panel title="Kubernetes warnings">
          <Notice>Loading Kubernetes warning evidence…</Notice>
        </Panel>
      ) : infra.isError ? (
        <Panel title="Kubernetes warnings">
          <Notice alert>
            Kubernetes warning source: {infra.error.message}
          </Notice>
        </Panel>
      ) : (
        <Observation value={infra.data} title="Kubernetes warnings">
          {(data) => (
            <>
              <p className="note">
                Warning events from the configured namespaces. Bounded event
                evidence · {format(data.eventsOmitted)} events omitted from this
                sample.
              </p>
              <DataTable
                data={
                  Array.isArray(data.events)
                    ? rows(data.events).filter(
                        (event) =>
                          String(event.type).toLowerCase() === "warning",
                      )
                    : undefined
                }
                name="Kubernetes warning events"
                filter={filter}
                columns={[
                  "name",
                  "namespace",
                  "kind",
                  "type",
                  "reason",
                  "count",
                  "lastTimestamp",
                ]}
              />
            </>
          )}
        </Observation>
      )}
      <Panel title="Read the evidence">
        <p className="note">
          Inspect the safe reason, source, queue, parked state, affected entity,
          attempts, and timestamps before following the relevant operating
          procedure.
        </p>
        <div className="detail-links">
          <a
            className="text-link"
            href="https://github.com/BenElferink/nft-market/blob/main/docs/gke.md"
            target="_blank"
            rel="noopener noreferrer"
          >
            Open operator runbook <ArrowUpRight size={12} aria-hidden="true" />
          </a>
        </div>
      </Panel>
    </>
  );
}
function Sources({ data, filter }: { data: unknown; filter: string }) {
  const root = record(data);
  const payload = root.data;
  const entries = Array.isArray(record(payload).sources)
    ? record(payload).sources
    : Array.isArray(payload)
      ? payload
      : Array.isArray(root.sources)
        ? root.sources
        : Array.isArray(data)
          ? data
          : Object.values(record(payload)).filter(
              (value) => record(value).status,
            );
  return (
    <>
      <Panel title="Collection sources">
        <DataTable
          data={entries}
          name="Collection sources"
          filter={filter}
          columns={[
            "section",
            "source",
            "status",
            "sampledAt",
            "lastSuccessAt",
            "intervalSeconds",
            "reason",
          ]}
        />
      </Panel>
      <Panel title="History coverage / retained samples">
        <p className="note">
          Actual coverage is the oldest through newest retained sample for each
          source. A retention target does not guarantee a complete history;
          collection gaps remain visible.
        </p>
        {rows(entries)
          .filter(
            (source) =>
              !filter ||
              JSON.stringify(source)
                .toLowerCase()
                .includes(filter.toLowerCase()),
          )
          .map((source, index) => {
            const coverage = record(source.historyCoverage);
            const retention = numeric(coverage.retentionSeconds);
            const available = coverage.status === "available";
            const oldest =
              available && typeof coverage.oldestAt === "string"
                ? coverage.oldestAt
                : null;
            const newest =
              available && typeof coverage.newestAt === "string"
                ? coverage.newestAt
                : null;
            return (
              <section
                className="data-section"
                key={`${source.section}-${index}`}
              >
                <h3>
                  {format(source.section)} / history{" "}
                  <Badge status={coverage.status ?? "unavailable"} />
                </h3>
                <dl className="data-grid">
                  <div>
                    <dt>Oldest retained sample</dt>
                    <dd>
                      {oldest ? (
                        <time dateTime={oldest}>{time(oldest)}</time>
                      ) : (
                        "No retained sample"
                      )}
                    </dd>
                  </div>
                  <div>
                    <dt>Newest retained sample</dt>
                    <dd>
                      {newest ? (
                        <time dateTime={newest}>{time(newest)}</time>
                      ) : (
                        "No retained sample"
                      )}
                    </dd>
                  </div>
                  <div>
                    <dt>Retained points</dt>
                    <dd>{format(available ? coverage.points : null)}</dd>
                  </div>
                  <div>
                    <dt>Retention target</dt>
                    <dd>
                      {retention === null
                        ? "Unknown"
                        : `${format(retention / 86400)} days`}
                    </dd>
                  </div>
                  <div>
                    <dt>History cadence</dt>
                    <dd>{format(coverage.cadenceSeconds)} seconds</dd>
                  </div>
                  <div>
                    <dt>Actual coverage</dt>
                    <dd>
                      {oldest && newest
                        ? `${duration(Math.max(0, (Date.parse(newest) - Date.parse(oldest)) / 1000))} between oldest and newest`
                        : available
                          ? "History has not accumulated"
                          : "History coverage unavailable"}
                    </dd>
                  </div>
                </dl>
              </section>
            );
          })}
      </Panel>
      <Panel title="Collection boundary">
        <div className="code-boundary">
          Browser → private API → stored snapshots
          <br />
          Collector → local Kubernetes / PostgreSQL / Ogmios
          <br />
          Collector → bounded local history
        </div>
        <p className="note">
          Every observation includes its source, collection state, last sample,
          last successful collection, and interval. Unknown, unsupported, stale,
          and partial coverage remain explicit.
        </p>
        <p className="note">
          The browser reads stored evidence. It has no operational controls.
        </p>
      </Panel>
    </>
  );
}
const detailKinds = new Set([
  "policies",
  "venues",
  "windows",
  "failures",
  "workloads",
  "resync",
  "tables",
]);
function DetailPanel() {
  const [params, setParams] = useSearchParams();
  const kind = params.get("detail") ?? "";
  const entity = params.get("entity") ?? "";
  const cursor = params.get("cursor") ?? "";
  const title = useRef<HTMLHeadingElement>(null);
  const valid = detailKinds.has(kind);
  const previousFocus = useRef(
    document.activeElement instanceof HTMLElement
      ? document.activeElement
      : null,
  );
  const query = useQuery({
    queryKey: ["details", kind, entity, cursor],
    enabled: valid,
    queryFn: ({ signal }) => {
      const query = new URLSearchParams({ limit: "50" });
      if (entity) query.set("entity", entity);
      if (cursor) query.set("cursor", cursor);
      return request<ResponseFor<"/api/v1/details/{kind}">>(
        `/api/v1/details/${kind}?${query}`,
        { signal },
      );
    },
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const payload = record(query.data);
  const body = record(payload.data);
  const data = Array.isArray(payload.items) ? payload : body;
  const next = typeof data.nextCursor === "string" ? data.nextCursor : null;
  function close() {
    const updated = new URLSearchParams(params);
    updated.delete("detail");
    updated.delete("entity");
    updated.delete("cursor");
    setParams(updated);
    requestAnimationFrame(() => {
      const target = previousFocus.current?.isConnected
        ? previousFocus.current
        : document.getElementById("main");
      target?.focus();
    });
  }
  useEffect(() => {
    title.current?.focus();
  }, [kind, entity]);
  return (
    <aside
      className="detail-panel panel"
      aria-label="Selected resource details"
      onKeyDown={(event) => {
        if (event.key === "Escape") {
          event.stopPropagation();
          close();
        }
      }}
    >
      <div className="panel-head">
        <h2 tabIndex={-1} ref={title}>
          {label(kind)} / evidence
        </h2>
        <button
          className="quiet"
          onClick={close}
          aria-label="Close resource details"
        >
          <X size={16} />
        </button>
      </div>
      {entity ? <p className="detail-entity mono">{entity}</p> : null}
      {!valid ? (
        <Notice alert>This detail type is not supported.</Notice>
      ) : query.isPending ? (
        <Notice>Loading selected evidence…</Notice>
      ) : query.isError ? (
        <Notice alert>{query.error.message}</Notice>
      ) : (
        <>
          {payload.status ? (
            <Freshness observation={payload} compact />
          ) : (
            <p className="note">
              Live read of allowlisted evidence · timestamps are shown on each
              record.
            </p>
          )}
          <DataContent data={data.items} title={`${label(kind)} details`} />
          <div className="pagination">
            {cursor ? (
              <button
                onClick={() => {
                  const updated = new URLSearchParams(params);
                  updated.delete("cursor");
                  setParams(updated);
                }}
              >
                First page
              </button>
            ) : null}
            {next ? (
              <button
                onClick={() => {
                  const updated = new URLSearchParams(params);
                  updated.set("cursor", next);
                  setParams(updated);
                }}
              >
                Next page <ArrowUpRight size={12} />
              </button>
            ) : (
              <small>End of available records</small>
            )}
          </div>
        </>
      )}
    </aside>
  );
}

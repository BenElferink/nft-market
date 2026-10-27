import { useEffect, useRef } from "react";
import { useMutation, useQuery, useQueryClient, type Query } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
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
import { Pipeline } from "./Pipeline";
import { DatabaseWorkspace } from "./DatabaseWorkspace";
import { RuntimeEvidence } from "./RuntimeEvidence";

const definitions = {
  infrastructure: {
    title: "Infrastructure",
    eyebrow: "RESOURCES / OWNERS",
    description:
      "Workloads, containers, storage, and the resources they actually use.",
  },
  indexers: {
    title: "Pipeline",
    eyebrow: "PIPELINE / OBSERVATORY",
    description:
      "Chain history becomes policies, assets, and marketplace activity.",
  },
  database: {
    title: "Database & storage",
    eyebrow: "PERSISTENCE / CAPACITY",
    description:
      "See what is busy, what is growing, and whether recovery is protected.",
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
type PlatformCollection = {
  controller: AbortController;
  query: Query | undefined;
};
export function Screen({ name }: { name: ScreenName }) {
  const client = useQueryClient();
  const runtime = useQuery({
    queryKey: ["runtime"],
    queryFn: ({ signal }) => get("/api/v1/runtime", signal),
    enabled: name !== "failures",
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const platformRequest = useRef<AbortController | null>(null);
  useEffect(() => () => {
    platformRequest.current?.abort();
    platformRequest.current = null;
  }, [name]);
  const platform = useMutation({
    mutationKey: ["runtime-platform", name],
    mutationFn: async ({ query, controller }: PlatformCollection) => {
      try {
        if (!query || client.getQueryCache().find({ queryKey: ["runtime"], exact: true }) !== query) controller.abort();
        controller.signal.throwIfAborted();
        const data = await request<ResponseFor<"/api/v1/runtime">>("/api/v1/runtime?refresh=platform", { signal: controller.signal });
        // Clearing a session replaces its query object even if a late fetch
        // ignores cancellation. It must never recreate or overwrite that cache.
        if (!controller.signal.aborted && query && client.getQueryCache().find({ queryKey: ["runtime"], exact: true }) === query) {
          client.setQueryData(["runtime"], data);
        }
        return data;
      } finally {
        if (platformRequest.current === controller) platformRequest.current = null;
      }
    },
  });
  function collectPlatform() {
    // Capture the owner action before an offline mutation can pause dispatch.
    const controller = new AbortController();
    platformRequest.current?.abort();
    platformRequest.current = controller;
    platform.mutate({ controller, query: client.getQueryCache().find({ queryKey: ["runtime"], exact: true }) });
  }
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
  const showDetails =
    params.has("detail") &&
    (["infrastructure", "failures", "sources"].includes(name) ||
      (name === "database" &&
        ["tables", "indexes", "sessions", "locks"].includes(
          params.get("detail") ?? "",
        )));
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
      {query.data || name === "failures" || name === "indexers" ? (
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
              showDetails ? "content-layout with-detail" : "content-layout"
            }
          >
            <div className="screen-content">
              {name === "infrastructure" ? (
                <RuntimeEvidence data={runtime.data} view={name} collect={collectPlatform} collecting={platform.isPending} error={runtime.error?.message ?? platform.error?.message} />
              ) : null}
              {name === "infrastructure" ? (
                runtime.data?.platform === "cloud-run" ? (
                  <details className="legacy-evidence">
                    <summary>Kubernetes history · not applicable to the selected runtime</summary>
                    <Notice>These retained Kubernetes observations do not describe Cloud Run health or capacity.</Notice>
                    <Infrastructure observation={response} filter={filter} />
                  </details>
                ) : <Infrastructure observation={response} filter={filter} />
              ) : name === "indexers" ? (
                <Pipeline observation={response} loading={query.isPending} />
              ) : name === "database" ? (
                <DatabaseWorkspace observation={response} filter={filter} />
              ) : name === "failures" ? (
                <Failures observation={response} filter={filter} />
              ) : (
                <Sources data={query.data} filter={filter} platform={runtime.data?.platform} />
              )}
              {name === "indexers" ? (
                <details className="legacy-evidence">
                  <summary>Worker, provider, recovery, archive & capacity evidence</summary>
                  <RuntimeEvidence data={runtime.data} view={name} collect={collectPlatform} collecting={platform.isPending} error={runtime.error?.message ?? platform.error?.message} />
                </details>
              ) : name === "database" || name === "sources" ? (
                <RuntimeEvidence data={runtime.data} view={name} collect={collectPlatform} collecting={platform.isPending} error={runtime.error?.message ?? platform.error?.message} />
              ) : null}
            </div>
            {showDetails ? <DetailPanel /> : null}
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
function scaleCount(value: unknown): number | null {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0 ? value : null;
}
function Workloads({ data, filter }: { data: RecordData; filter: string }) {
  if (!Array.isArray(data.workloads))
    return (
      <p className="empty">Workload inventory is unavailable in this sample.</p>
    );
  const workloads: RecordData[] = rows(data.workloads).map((row) => ({
    ...row,
    uid: typeof row.uid === "string" && row.uid ? row.uid : null,
    desiredReplicas: scaleCount(row.desiredReplicas),
    observedReplicas: scaleCount(row.observedReplicas),
    readyReplicas: scaleCount(row.readyReplicas),
    updatedReplicas: scaleCount(row.updatedReplicas),
    generation: scaleCount(row.generation),
    observedGeneration: scaleCount(row.observedGeneration),
    generationCurrent: typeof row.generationCurrent === "boolean" ? row.generationCurrent : null,
  }));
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
              "desiredReplicas",
              "observedReplicas",
              "readyReplicas",
              "updatedReplicas",
              "generation",
              "observedGeneration",
              "generationCurrent",
              "uid",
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
            <p className="note">Desired counts are owner configuration. Observed, ready and updated replicas come from controller status; matching generations alone do not prove readiness. Pod totals below are separate observations. Missing or legacy fields remain unknown.</p>
            <Workloads data={data} filter={filter} />
            <section className="data-section" aria-label="CNPG pooler owner evidence">
              <h3>CNPG pooler owners <Badge status={data.poolersStatus} /></h3>
              <p className="note">Desired instances are configuration, not verified Pooler readiness. Generated Deployment observations remain separate; names alone do not establish their relationship. Pooler owner rows do not add resource totals.</p>
              <DataTable name="CNPG pooler owner configuration" data={Array.isArray(data.poolers) ? rows(data.poolers).map((row) => ({ ...row, uid: typeof row.uid === "string" && row.uid ? row.uid : null, generation: scaleCount(row.generation), desiredInstances: scaleCount(row.desiredInstances) })) : null} filter={filter} columns={["name", "namespace", "cluster", "desiredInstances", "generation", "uid"]} />
            </section>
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
function Failures({
  observation,
  filter,
}: {
  observation: unknown;
  filter: string;
}) {
  const [params, setParams] = useSearchParams();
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
function Sources({ data, filter, platform }: { data: unknown; filter: string; platform?: "legacy" | "cloud-run" }) {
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
          {platform === "cloud-run" ? <>Continuous worker → PostgreSQL snapshots / bounded local history<br />Owner collection → fixed native Cloud Run / Cloud SQL evidence</> : platform === "legacy" ? <>Collector → local Kubernetes / PostgreSQL<br />Provider admission → stored SQL evidence<br />Collector → bounded local history</> : <>Selected runtime collection boundary is unknown</>}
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
  "indexes",
  "sessions",
  "locks",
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

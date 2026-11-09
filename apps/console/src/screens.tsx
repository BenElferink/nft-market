import { useEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
import { ArrowUpRight, Search, X } from "lucide-react";
import { get, request, type ResponseFor } from "./api";
import {
  Badge,
  DataContent,
  DataTable,
  DetailLink,
  Freshness,
  Notice,
  Panel,
} from "./components";
import { age, format, label, numeric, record, rows, time } from "./format";
import { Pipeline } from "./Pipeline";
import { DatabaseWorkspace } from "./DatabaseWorkspace";
import { RuntimeEvidence } from "./RuntimeEvidence";
import { Overview, RenderLayout } from "./Overview";

const definitions = {
  overview: {
    title: "System overview",
    eyebrow: "RENDER / OPERATIONS",
    description:
      "Indexing progress, broker observations, and the work that needs attention.",
  },
  infrastructure: {
    title: "Render runtime",
    eyebrow: "RENDER / SERVICES",
    description:
      "Broker observations, activation boundaries, and native evidence gaps.",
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
export function Screen({ name }: { name: ScreenName }) {
  const [params, setParams] = useSearchParams();
  const runtime = useQuery({
    queryKey: ["runtime"],
    queryFn: ({ signal }) => get("/api/v1/runtime", signal),
    enabled:
      name !== "failures" &&
      (name !== "database" || params.get("tab") === "durability"),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const filter = params.get("q") ?? "";
  const path =
    name === "infrastructure"
      ? "/api/v1/runtime"
      : name === "overview"
        ? "/api/v1/indexers"
        : (`/api/v1/${name}` as const);
  const failureCursor =
    name === "failures" ? (params.get("failureCursor") ?? "") : "";
  const screenQuery = useQuery({
    enabled: name !== "infrastructure",
    queryKey: [
      "screen",
      name === "overview" ? "indexers" : name,
      failureCursor,
    ],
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
    refetchInterval: name === "database" ? 60_000 : 15_000,
    refetchIntervalInBackground: false,
  });
  const query = name === "infrastructure" ? runtime : screenQuery;
  const page = definitions[name];
  const response = record(query.data);
  const showDetails =
    params.has("detail") &&
    (["failures", "sources"].includes(name) ||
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
            ? "Reading stored evidence…"
            : query.data
              ? `${response.sampledAt ? `Sampled ${age(response.sampledAt)}` : "Source evidence loaded"}`
              : "Awaiting source"}
          <small>
            Visible-tab refresh · {name === "database" ? "60s" : "15s"}
          </small>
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
      {query.data ||
      name === "failures" ||
      name === "indexers" ||
      name === "overview" ||
      name === "infrastructure" ? (
        <>
          <div className="screen-toolbar">
            {name === "overview" || name === "infrastructure" ? null : (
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
            )}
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
                <>
                  <RenderLayout />
                  <RuntimeEvidence data={runtime.data} view={name} />
                </>
              ) : null}
              {name === "infrastructure" ? null : name === "overview" ? (
                <Overview
                  observation={response}
                  runtime={runtime.data}
                  runtimeError={runtime.error?.message}
                  runtimeLoading={runtime.isPending}
                />
              ) : name === "indexers" ? (
                <Pipeline observation={response} loading={query.isPending} />
              ) : name === "database" ? (
                <>
                  <DatabaseWorkspace observation={response} filter={filter} />
                  {params.get("tab") === "durability" ? (
                    <RuntimeEvidence
                      data={runtime.data}
                      view="database"
                      error={runtime.error?.message}
                    />
                  ) : null}
                </>
              ) : name === "failures" ? (
                <Failures observation={response} filter={filter} />
              ) : (
                <Sources
                  data={query.data}
                  filter={filter}
                  platform={runtime.data?.platform}
                />
              )}
              {name === "indexers" ? (
                <details className="runtime-details">
                  <summary>
                    Worker, provider, recovery & archive evidence
                  </summary>
                  <RuntimeEvidence
                    data={runtime.data}
                    view={name}
                    error={runtime.error?.message}
                  />
                </details>
              ) : name === "sources" ? (
                <RuntimeEvidence
                  data={runtime.data}
                  view={name}
                  error={runtime.error?.message}
                />
              ) : null}
            </div>
            {showDetails ? <DetailPanel /> : null}
          </div>
        </>
      ) : null}
    </>
  );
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
            href="https://github.com/BenElferink/nft-market/blob/main/docs/operator-capabilities.md"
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
function Sources({
  data,
  filter,
  platform,
}: {
  data: unknown;
  filter: string;
  platform?: "render";
}) {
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
          {platform === "render" ? (
            <>
              Private broker → SQL observations / bounded local history
              <br />
              Console → stored SQL evidence only
              <br />
              Native platform and recovery evidence require independent
              verification
            </>
          ) : (
            <>Selected runtime collection boundary is unknown</>
          )}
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

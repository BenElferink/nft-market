import { useEffect, useId, type KeyboardEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
import {
  ArrowDownRight,
  ArrowUpRight,
  ChevronDown,
  ChevronRight,
  CircleDot,
  Link2,
  Network,
  X,
} from "lucide-react";
import type { components } from "./schema";
import { get } from "./api";
import { Badge, DataContent, Freshness, Notice, Panel } from "./components";
import { age, format, label, numeric, record, rows } from "./format";
import { chartPoints, History } from "./history";
import { useInspector } from "./useInspector";

type Node = components["schemas"]["PipelineNode"];
const stageGroups = [
  {
    id: "indexing",
    title: "Indexing pipeline",
    description:
      "Verified chain history feeds asset catalog and market discovery.",
    stages: ["history", "catalog", "market"],
  },
  {
    id: "fixers",
    title: "Fixers",
    description:
      "Repair missing data and replay targeted work independently of normal indexing.",
    stages: ["repair", "datum", "resync"],
  },
];
const stagePresentation: Record<string, { purpose: string; path: string[] }> = {
  history: {
    purpose: "Read chain history and establish verified coverage.",
    path: ["History", "Discovery jobs"],
  },
  catalog: {
    purpose: "Turn discovered policies into indexed assets and metadata.",
    path: ["Shards", "Policies", "Scan windows", "Asset jobs"],
  },
  market: {
    purpose: "Discover marketplace activity across venue addresses.",
    path: ["Venues", "Streams", "Windows", "Jobs"],
  },
  repair: {
    purpose: "Rebuild missing metadata from accepted chain history.",
    path: ["Repair cursor", "Repair jobs"],
  },
  datum: {
    purpose:
      "Recover missing datum data; accepted unavailable entries stay dormant until verified bytes appear.",
    path: ["Waiting gates", "Repair jobs"],
  },
  resync: {
    purpose: "Replay targeted policy and venue history.",
    path: ["Targets", "Streams", "Windows", "Jobs"],
  },
};
function focusHierarchy() {
  requestAnimationFrame(() => {
    const heading = document.querySelector<HTMLElement>(".hierarchy-panel h2");
    if (heading) {
      heading.tabIndex = -1;
      heading.focus();
      heading.scrollIntoView?.({ block: "start" });
    }
  });
}
function nodes(value: unknown): Node[] {
  return Array.isArray(value)
    ? value.filter((item): item is Node => {
        const row = record(item);
        return (
          typeof row.id === "string" &&
          typeof row.kind === "string" &&
          typeof row.label === "string" &&
          typeof row.state === "string"
        );
      })
    : [];
}
function sum(data: unknown, key: string) {
  if (!Array.isArray(data)) return null;
  const values = rows(data).map((row) => numeric(row[key]));
  return values.every((value) => value !== null)
    ? values.reduce<number>((total, value) => total + (value ?? 0), 0)
    : null;
}
export function Sparkline({
  points,
  metric,
  name,
}: {
  points: unknown;
  metric: string;
  name: string;
}) {
  const data = chartPoints(points, metric, 60_000);
  const known = data.filter((point) => point.value !== null);
  if (!known.length)
    return <span className="spark-empty">No retained trend</span>;
  const values = known.map((point) => point.value as number);
  const min = Math.min(...values);
  const max = Math.max(...values);
  const first = Date.parse(data[0].sampledAt);
  const last = Date.parse(data.at(-1)!.sampledAt);
  const coords = data.map((point) => ({
    x:
      2 +
      ((Date.parse(point.sampledAt) - first) / Math.max(1, last - first)) * 116,
    y:
      point.value === null
        ? null
        : 29 - ((point.value - min) / Math.max(1, max - min)) * 24,
  }));
  const path = coords
    .map((point, index) =>
      point.y === null
        ? ""
        : `${index > 0 && coords[index - 1].y !== null ? "L" : "M"}${point.x.toFixed(1)},${point.y.toFixed(1)}`,
    )
    .join(" ");
  return (
    <svg
      className="mini-spark"
      viewBox="0 0 120 34"
      role="img"
      aria-label={`${name}: ${known.length} observed samples; latest ${format(known.at(-1)?.value, metric)}. Gaps remain visible.`}
    >
      <path d={path} fill="none" stroke="currentColor" strokeWidth="1.5" />
      {coords
        .filter((point) => point.y !== null)
        .map((point, i) => (
          <circle
            key={i}
            cx={point.x}
            cy={point.y!}
            r="1.6"
            fill="currentColor"
          />
        ))}
    </svg>
  );
}
function StateBar({ metrics }: { metrics: unknown }) {
  const data = record(metrics);
  const values = ["ready", "leased", "delayed", "exhausted"]
    .map((key) => ({ key, value: numeric(data[key]) }))
    .filter((item) => item.value !== null && item.value >= 0);
  const dormant = numeric(data.dormant);
  const total = values.reduce((sum, item) => sum + (item.value ?? 0), 0);
  if (!values.length) return null;
  return (
    <div className="state-strip">
      <div className="state-bar" aria-hidden="true">
        {(total > 0 ? values : []).map((item) => (
          <span
            key={item.key}
            className={`segment-${item.key}`}
            style={{ flex: item.value! / total }}
          />
        ))}
      </div>
      <span>
        {total === 0
          ? values.length === 4
            ? dormant !== null && dormant > 0
              ? "No runnable queue work · "
              : "No unfinished queue work · "
            : "Known queue counts are zero; other states unavailable · "
          : values.length < 4
            ? "Known queue states only · "
            : ""}
        {values
          .map((item) => `${label(item.key)} ${format(item.value)}`)
          .join(" · ")}
        {dormant !== null ? ` · Dormant ${format(dormant)}` : ""}
      </span>
    </div>
  );
}
function MetricPairs({ metrics }: { metrics: unknown }) {
  const entries = Object.entries(record(metrics));
  return entries.length ? (
    <dl className="node-metrics">
      {entries.slice(0, 40).map(([key, value]) => (
        <div key={key}>
          <dt>{label(key)}</dt>
          <dd>{format(value, key)}</dd>
        </div>
      ))}
    </dl>
  ) : (
    <span className="unknown">No numeric evidence</span>
  );
}
const policyCountKeys = ["assetUnits", "assetIdentities", "nftUnits"];
function PolicyAssets({ node }: { node: Node }) {
  const metrics = record(node.metrics);
  const details = record(node.details);
  const complete = details.countsCompleteness;
  return (
    <section className="data-section policy-assets" aria-label="Policy assets">
      <h3>Policy assets</h3>
      <dl className="node-metrics">
        {[
          ["assetUnits", "Catalog assets"],
          ["assetIdentities", "Distinct identities"],
          ["nftUnits", "NFT assets"],
        ].map(([key, title]) => (
          <div key={key}>
            <dt>{title}</dt>
            <dd>{format(metrics[key])}</dd>
          </div>
        ))}
      </dl>
      <p className="policy-count-context">
        {complete === "complete"
          ? "Catalog caught up."
          : complete === "partial"
            ? "Partial catalog — indexing or recovery is unfinished."
            : "Catalog coverage is unknown."}{" "}
        These are catalog counts, not total chain supply.
      </p>
      <details className="count-definitions">
        <summary>Count definitions</summary>
        <p className="policy-count-context">
          Catalog assets count stored asset units. Distinct identities group
          recognized labelled counterparts. NFT assets follow the catalog’s
          quantity-one and label rules. Unknown counts have not been measured;
          zero is an observed value.
        </p>
      </details>
    </section>
  );
}
export function Pipeline({
  observation,
  loading = false,
}: {
  observation: unknown;
  loading?: boolean;
}) {
  const [params, setParams] = useSearchParams();
  const data = record(record(observation).data);
  const topology = record(data.topology);
  const stages = nodes(topology.stages);
  const wantedStage = params.get("stage") ?? "stage:history";
  const stage = stages.find((node) => node.id === wantedStage) ?? stages[0];
  const stageId = stage?.id ?? "stage:history";
  const open = new Set(
    params
      .getAll("open")
      .filter((value) => value.length > 0 && value.length <= 4096)
      .slice(0, 30),
  );
  if (!params.has("open")) open.add(stageId);
  const selectedId = params.get("node") ?? stageId;
  const explorerOpen =
    params.get("explore") === "1" || params.has("stage") || params.has("node");
  useEffect(() => {
    if (explorerOpen && selectedId === stageId) focusHierarchy();
  }, [explorerOpen, selectedId, stageId]);
  const q = params.get("q") ?? "";
  const state = params.get("state") ?? "";
  const history = useQuery({
    queryKey: ["history", "pipeline", "1h"],
    queryFn: ({ signal }) =>
      get(
        "/api/v1/history",
        signal,
        new URLSearchParams({ entity: "pipeline", range: "1h" }),
      ),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const points = record(history.data).points;
  function chooseStage(id: string) {
    setParams((current) => {
      const next = new URLSearchParams(current);
      next.set("stage", id);
      next.set("node", id);
      if (!next.getAll("open").includes(id)) next.append("open", id);
      return next;
    });
    focusHierarchy();
  }
  function select(id: string) {
    setParams((current) => {
      const next = new URLSearchParams(current);
      next.set("node", id);
      if (stages.some((stage) => stage.id === id)) {
        next.set("stage", id);
        if (!next.getAll("open").includes(id)) next.append("open", id);
      }
      return next;
    });
  }
  function toggle(id: string) {
    setParams((current) => {
      const next = new URLSearchParams(current);
      const values = new Set(current.getAll("open").filter(Boolean));
      if (!current.has("open")) values.add(stageId);
      if (values.has(id)) values.delete(id);
      else values.add(id);
      next.delete("open");
      if (!values.size) next.append("open", "");
      else
        [...values].slice(0, 30).forEach((value) => next.append("open", value));
      return next;
    });
  }
  function setState(value: string) {
    setParams((current) => {
      const next = new URLSearchParams(current);
      if (value) next.set("state", value);
      else next.delete("state");
      for (const key of [...next.keys()])
        if (key.startsWith("page.")) next.delete(key);
      return next;
    });
  }
  const covered = numeric(data.historyCoveredSlot);
  const historyLag = numeric(data.historyLagSlots);
  return (
    <div className="pipeline-workspace">
      <Panel
        title="Chain tip"
        className="cursor-panel"
        extra={<Badge status={data.tipStatus} />}
      >
        <div className="pipeline-tip">
          <div>
            <span className="eyebrow">
              {data.tipStatus === "ok"
                ? "Observed live slot"
                : "Last observed slot"}
            </span>
            <strong>{format(data.tipSlot)}</strong>
          </div>
          <div className="cursor-step">
            <span className="eyebrow">Covered through</span>
            <strong>{format(data.historyCoveredSlot)}</strong>
            <small>Verified history cursor</small>
          </div>
          <div className="cursor-step">
            <span className="eyebrow">Stable target</span>
            <strong>{format(data.stableTargetSlot)}</strong>
            <small>Node head − {format(data.stabilitySlots)} slots</small>
          </div>
          <div>
            <span className="eyebrow">Observed</span>
            <span>{age(data.tipObservedAt)}</span>
          </div>
          <div>
            <span className="eyebrow">Stability buffer</span>
            <span>{format(data.stabilitySlots)} slots</span>
          </div>
        </div>
        {data.tipReason ? (
          <p className="note">{format(data.tipReason)}</p>
        ) : null}
      </Panel>
      <div className="pipeline-vitals">
        <article>
          <span className="eyebrow">HISTORY / COVERED THROUGH</span>
          <strong>{format(covered)}</strong>
          <small>Accepted cursor {format(data.historyAcceptedSlot)}</small>
          <Sparkline
            points={points}
            metric="historyCoveredSlot"
            name="History covered slot"
          />
        </article>
        <article>
          <span className="eyebrow">DISTANCE / STABLE TARGET</span>
          <strong>
            {format(historyLag)} <em>slots</em>
          </strong>
          <small>Stable target {format(data.stableTargetSlot)}</small>
          <Sparkline
            points={points}
            metric="historyLagSlots"
            name="History lag"
          />
        </article>
        <article>
          <span className="eyebrow">QUEUES / READY WORK</span>
          <strong>{format(sum(data.queues, "ready"))}</strong>
          <small>
            {format(sum(data.queues, "parkedFailures"))} parked queue failures
          </small>
          <Sparkline points={points} metric="ready" name="Ready backlog" />
        </article>
      </div>
      <Panel
        title="Indexing & recovery"
        extra={
          <span className="chip">Normal indexing + independent fixers</span>
        }
        className="topology-panel"
      >
        {loading && !stages.length ? (
          <Notice>Loading pipeline topology…</Notice>
        ) : !stages.length ? (
          <Notice>
            Pipeline topology is unavailable in this collector sample. No
            hierarchy or counts have been inferred.
          </Notice>
        ) : (
          <>
            <div className="topology-groups">
              {stageGroups.map((group) => (
                <section
                  key={group.id}
                  className={`stage-group stage-group-${group.id}`}
                  aria-labelledby={`${group.id}-heading`}
                >
                  <header className="stage-group-heading">
                    <div>
                      <h3 id={`${group.id}-heading`}>{group.title}</h3>
                      <p>{group.description}</p>
                    </div>
                    <span className="chip">
                      {group.id === "indexing"
                        ? "Primary flow"
                        : "Recovery paths"}
                    </span>
                  </header>
                  <div className="stage-grid">
                    {group.stages.map((key) => {
                      const node = stages.find(
                        (item) => item.id === `stage:${key}`,
                      );
                      return (
                        <button
                          key={key}
                          className={`stage-card ${explorerOpen && node?.id === stageId ? "selected" : ""}`}
                          disabled={!node}
                          aria-label={`Open ${node?.label ?? label(key)} branch`}
                          aria-pressed={explorerOpen && node?.id === stageId}
                          onClick={() => node && chooseStage(node.id)}
                        >
                          <span className="stage-tag">
                            {group.id === "indexing"
                              ? {
                                  history: "CHAIN",
                                  catalog: "ASSETS",
                                  market: "MARKETS",
                                }[key]
                              : "FIX"}
                          </span>
                          <span className="stage-title">
                            {node?.label ?? label(key)}
                          </span>
                          <Badge status={node?.state} />
                          <span className="stage-purpose">
                            {stagePresentation[key]?.purpose}
                          </span>
                          {group.id === "indexing" && (
                            <span className="stage-connection">
                              <Network size={12} aria-hidden="true" />
                              {key === "history"
                                ? "Feeds catalog + market"
                                : "From verified history"}
                            </span>
                          )}
                          <div className="stage-primary-metric">
                            <strong>
                              {format(
                                node?.metrics?.[
                                  {
                                    history: "coveredSlot",
                                    catalog: "policies",
                                    market: "ready",
                                    repair: "slot",
                                    datum: "waitingJobs",
                                    resync: "incomplete",
                                  }[key] ?? ""
                                ],
                              )}
                            </strong>
                            <small>
                              {
                                {
                                  history: "verified slot",
                                  catalog: "policies observed",
                                  market: "jobs ready",
                                  repair: "repair slot",
                                  datum: "jobs waiting",
                                  resync: "unfinished targets",
                                }[key]
                              }
                            </small>
                          </div>
                          <StateBar metrics={node?.metrics} />
                          {node?.kind === "stage" &&
                          node?.id === "stage:datum" &&
                          numeric(node?.metrics?.acceptedUnavailable) !==
                            null ? (
                            <span className="stage-purpose">
                              Accepted unavailable{" "}
                              {format(node.metrics?.acceptedUnavailable)} ·
                              Dormant jobs {format(node.metrics?.dormantJobs)}.
                              These remain unresolved data gaps.
                            </span>
                          ) : null}
                          <span className="stage-corner">
                            <ArrowDownRight size={15} aria-hidden="true" />
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </section>
              ))}
            </div>
            <details className="dependency-list">
              <summary>
                <Network size={12} aria-hidden="true" /> Read dependency edges (
                {rows(topology.edges).length})
              </summary>
              <ul>
                {rows(topology.edges).map((edge, i) => (
                  <li key={i}>
                    <button
                      className="text-link"
                      onClick={() => chooseStage(String(edge.from))}
                    >
                      {stages.find((node) => node.id === edge.from)?.label ??
                        String(edge.from)}
                    </button>
                    <span>→ {format(edge.label)} →</span>
                    <button
                      className="text-link"
                      onClick={() => chooseStage(String(edge.to))}
                    >
                      {stages.find((node) => node.id === edge.to)?.label ??
                        String(edge.to)}
                    </button>
                  </li>
                ))}
              </ul>
            </details>
          </>
        )}
      </Panel>
      <div className="explorer-toggle-row">
        <span>Select a stage to follow its work, or open the explorer.</span>
        <button
          id="pipeline-explorer-toggle"
          aria-expanded={explorerOpen}
          aria-controls="pipeline-explorer"
          onClick={() => {
            setParams((current) => {
              const next = new URLSearchParams(current);
              if (explorerOpen) {
                for (const key of [...next.keys()])
                  if (
                    ["stage", "node", "open", "explore", "state"].includes(
                      key,
                    ) ||
                    key.startsWith("page.")
                  )
                    next.delete(key);
              } else next.set("explore", "1");
              return next;
            });
            if (!explorerOpen) focusHierarchy();
          }}
        >
          {explorerOpen ? "Hide explorer" : "Explore pipeline"}
          <ArrowDownRight size={15} aria-hidden="true" />
        </button>
      </div>
      {stage && explorerOpen ? (
        <div id="pipeline-explorer" className="pipeline-detail-layout">
          <Panel
            title={`${stage.label} / work hierarchy`}
            extra={<Badge status={stage.state} />}
            className="hierarchy-panel"
          >
            <div className="branch-context">
              <p>{stagePresentation[stageId.replace("stage:", "")]?.purpose}</p>
              <ol aria-label="Hierarchy levels">
                {(
                  stagePresentation[stageId.replace("stage:", "")]?.path ?? []
                ).map((level) => (
                  <li key={level}>{level}</li>
                ))}
              </ol>
            </div>
            <div className="hierarchy-toolbar">
              <label>
                Job state
                <select
                  aria-label="Filter pipeline job state"
                  value={state}
                  onChange={(event) => setState(event.target.value)}
                >
                  <option value="">All states</option>
                  {[
                    "ready",
                    "leased",
                    "delayed",
                    "exhausted",
                    "dormant",
                    "retryable",
                    "parked",
                    "complete",
                    "unknown",
                  ].map((value) => (
                    <option key={value} value={value}>
                      {label(value)}
                    </option>
                  ))}
                </select>
              </label>
              <span>
                Expand a row to see its work. Select its name for details.
              </span>
            </div>
            <ul className="pipeline-tree" aria-label="Pipeline work hierarchy">
              <Branch
                node={stage}
                depth={0}
                open={open}
                selectedId={selectedId}
                q={q}
                state={state}
                select={select}
                toggle={toggle}
              />
            </ul>
          </Panel>
          <NodeInspector
            stages={stages}
            selectedId={selectedId}
            observation={observation}
            select={select}
          />
        </div>
      ) : null}
      {!stage && explorerOpen && params.has("node") ? (
        <NodeInspector
          stages={stages}
          selectedId={selectedId}
          observation={observation}
          select={select}
        />
      ) : null}
      <details className="history-disclosure">
        <summary>Historical pipeline evidence</summary>
        <History
          defaultEntity="pipeline"
          allowedEntities={["pipeline"]}
          title="Pipeline / observed history"
          stageId={stage?.id}
        />
      </details>
    </div>
  );
}
function Branch({
  node,
  depth,
  open,
  selectedId,
  q,
  state,
  select,
  toggle,
}: {
  node: Node;
  depth: number;
  open: Set<string>;
  selectedId: string;
  q: string;
  state: string;
  select: (id: string) => void;
  toggle: (id: string) => void;
}) {
  const [params, setParams] = useSearchParams();
  const expanded = open.has(node.id);
  const id = useId();
  const pageKey = `page.${node.id}`;
  const cursor = params.get(pageKey) ?? "";
  const jobOnlyParent = ["window", "datum", "history", "repair"].includes(
    node.kind,
  );
  const requestedState = jobOnlyParent ? state : "";
  const children = useQuery({
    queryKey: ["pipeline-children", node.id, cursor, requestedState],
    enabled: expanded && node.hasChildren && depth < 12,
    queryFn: ({ signal }) =>
      get(
        "/api/v1/pipeline/children",
        signal,
        new URLSearchParams({
          parent: node.id,
          limit: "50",
          ...(cursor ? { cursor } : {}),
          ...(requestedState ? { state: requestedState } : {}),
        }),
      ),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const items = nodes(children.data?.items);
  const visible = items.filter(
    (item) =>
      (item.kind !== "job" || !state || item.state === state) &&
      (!q ||
        item.label.toLowerCase().includes(q.toLowerCase()) ||
        open.has(item.id)),
  );
  function page(after: string | null) {
    setParams((current) => {
      const next = new URLSearchParams(current);
      if (after) next.set(pageKey, after);
      else next.delete(pageKey);
      return next;
    });
  }
  function keys(event: KeyboardEvent<HTMLButtonElement>) {
    if (event.key === "ArrowRight" && node.hasChildren && !expanded) {
      event.preventDefault();
      toggle(node.id);
    } else if (event.key === "ArrowLeft" && expanded) {
      event.preventDefault();
      toggle(node.id);
    } else if (["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) {
      const list = event.currentTarget.closest(".pipeline-tree");
      const buttons = [
        ...(list?.querySelectorAll<HTMLButtonElement>(
          "button[data-node-select]",
        ) ?? []),
      ];
      const index = buttons.indexOf(event.currentTarget);
      const next =
        event.key === "Home"
          ? 0
          : event.key === "End"
            ? buttons.length - 1
            : Math.max(
                0,
                Math.min(
                  buttons.length - 1,
                  index + (event.key === "ArrowDown" ? 1 : -1),
                ),
              );
      event.preventDefault();
      buttons[next]?.focus();
    }
  }
  return (
    <li className="tree-node">
      <div className={`tree-row ${selectedId === node.id ? "selected" : ""}`}>
        <button
          className="tree-toggle"
          disabled={!node.hasChildren || depth >= 12}
          aria-label={`${expanded ? "Collapse" : "Expand"} ${node.label}`}
          aria-expanded={node.hasChildren ? expanded : undefined}
          aria-controls={node.hasChildren ? id : undefined}
          onClick={() => toggle(node.id)}
        >
          {node.hasChildren ? (
            expanded ? (
              <ChevronDown size={13} />
            ) : (
              <ChevronRight size={13} />
            )
          ) : (
            <CircleDot size={11} />
          )}
        </button>
        <button
          className="node-select"
          data-node-select
          onKeyDown={keys}
          onClick={() => select(node.id)}
          aria-pressed={selectedId === node.id}
        >
          <span className="node-kind">{label(node.kind)}</span>
          <strong>{node.label}</strong>
        </button>
        <Badge status={node.state} />
        <span className="row-metric">
          {node.kind === "policy" ? (
            <>
              <span className="policy-row-assets">
                {format(node.metrics?.assetUnits)} <small>catalog assets</small>
              </span>
              <span>
                {format(node.metrics?.cursorSlot)} <small>cursor slot</small>
              </span>
            </>
          ) : (
            Object.entries(node.metrics ?? {})
              .slice(0, 1)
              .map(([key, value]) => (
                <span key={key}>
                  {format(value, key)} <small>{label(key)}</small>
                </span>
              ))
          )}
        </span>
      </div>
      {expanded && node.hasChildren ? (
        <div id={id} className="tree-children">
          {children.isPending ? (
            <p className="empty">Loading {node.label}…</p>
          ) : children.isError ? (
            <Notice alert>{children.error.message}</Notice>
          ) : (
            <>
              <ul>
                {visible.map((child) => (
                  <Branch
                    key={child.id}
                    node={child}
                    depth={depth + 1}
                    open={open}
                    selectedId={selectedId}
                    q={q}
                    state={state}
                    select={select}
                    toggle={toggle}
                  />
                ))}
              </ul>
              {!visible.length ? (
                <p className="empty">
                  {q
                    ? "No loaded labels match this filter."
                    : "No child work returned for this state."}
                </p>
              ) : null}
              <div className="pagination">
                {cursor ? (
                  <button onClick={() => page(null)}>
                    First page of {node.label}
                  </button>
                ) : null}
                {children.data?.nextCursor ? (
                  <button onClick={() => page(children.data.nextCursor)}>
                    Next page of {node.label}
                  </button>
                ) : (
                  <small>End of this branch</small>
                )}
              </div>
            </>
          )}
        </div>
      ) : null}
    </li>
  );
}
function NodeInspector({
  stages,
  selectedId,
  observation,
  select,
}: {
  stages: Node[];
  selectedId: string;
  observation: unknown;
  select: (id: string) => void;
}) {
  const [params, setParams] = useSearchParams();
  const stage = stages.find((node) => node.id === selectedId);
  const detail = useQuery({
    queryKey: ["pipeline-node", selectedId],
    enabled: !!selectedId && !stage,
    queryFn: ({ signal }) =>
      get(
        "/api/v1/pipeline/node",
        signal,
        new URLSearchParams({ id: selectedId }),
      ),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const node = stage ?? detail.data;
  const explicitSelection = params.has("node");
  const {
    heading: inspectorHeading,
    close: closeInspector,
    onKeyDown: inspectorKeyDown,
  } = useInspector(
    explicitSelection ? selectedId : "",
    ".hierarchy-panel h2",
    () => {
      setParams((current) => {
        const next = new URLSearchParams(current);
        next.delete("node");
        return next;
      });
    },
    !stage,
  );
  return (
    <aside
      className="node-inspector panel"
      aria-label={
        explicitSelection
          ? "Pipeline node inspector"
          : "Pipeline branch summary"
      }
      data-inspector
      onKeyDown={inspectorKeyDown}
    >
      <div className="panel-head">
        <h2 ref={inspectorHeading} tabIndex={-1}>
          Selected evidence
        </h2>
        {params.has("node") ? (
          <button
            className="quiet"
            aria-label="Close selected pipeline node"
            onClick={closeInspector}
          >
            <X size={15} />
          </button>
        ) : null}
      </div>
      {detail.isPending && !stage ? (
        <Notice>Loading selected pipeline node…</Notice>
      ) : detail.isError && !node ? (
        <Notice alert>{detail.error.message}</Notice>
      ) : node ? (
        <>
          {detail.isError ? (
            <Notice alert>
              {detail.error.message} Previously loaded evidence is retained
              below.
            </Notice>
          ) : null}
          <span className="eyebrow">{label(node.kind)} / READ ONLY</span>
          {node.kind !== "stage" ? (
            <nav className="node-location" aria-label="Selected work location">
              <button
                className="text-link"
                onClick={() => {
                  select(params.get("stage") ?? "stage:history");
                  focusHierarchy();
                }}
              >
                Back to branch
              </button>
              {node.relations
                ?.filter((relation) => relation.label === "Parent")
                .map((parent) => (
                  <button
                    key={parent.id}
                    className="text-link"
                    onClick={() => select(parent.id)}
                  >
                    ↑ {label(parent.kind)}
                  </button>
                ))}
              <span>{label(node.kind)}</span>
            </nav>
          ) : null}
          <h3 className="inspector-title">{node.label}</h3>
          <Badge status={node.state} />
          <Freshness observation={observation} compact />
          {node.kind === "policy" ? <PolicyAssets node={node} /> : null}
          <MetricPairs
            metrics={
              node.kind === "policy"
                ? Object.fromEntries(
                    Object.entries(node.metrics ?? {}).filter(
                      ([key]) => !policyCountKeys.includes(key),
                    ),
                  )
                : node.metrics
            }
          />
          <StateBar metrics={node.metrics} />
          {node.relations?.length ? (
            <section className="data-section">
              <h3>
                <Link2 size={13} aria-hidden="true" /> Related dependencies
              </h3>
              <div className="relation-links">
                {node.relations.map((relation) => (
                  <button key={relation.id} onClick={() => select(relation.id)}>
                    <span>
                      <small>{label(relation.kind)}</small>
                      {relation.label}
                    </span>
                    <ArrowUpRight size={13} />
                  </button>
                ))}
              </div>
            </section>
          ) : null}
          <section className="data-section">
            <h3>Source evidence</h3>
            <DataContent
              data={node.details}
              title="Selected pipeline node evidence"
            />
          </section>
        </>
      ) : (
        <p className="empty">
          Select a stage or work item to inspect its actual evidence.
        </p>
      )}
    </aside>
  );
}

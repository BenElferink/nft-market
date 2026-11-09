import { useEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useLocation } from "react-router";
import {
  ArrowDown,
  ArrowUpRight,
  Database,
  Layers3,
  Radio,
  ShieldCheck,
  TriangleAlert,
} from "lucide-react";
import { get } from "./api";
import { Badge, Freshness, Notice } from "./components";
import { age, numeric, recent, record, rows } from "./format";
import { Pipeline } from "./Pipeline";
import { ProviderFocus } from "./ProviderFocus";
import { RuntimeEvidence } from "./RuntimeEvidence";
import { Diagnostics } from "./Diagnostics";
import type { ScreenName } from "./screens";

export function ControlRoom({ focus }: { focus: ScreenName }) {
  const location = useLocation();
  const pipeline = useQuery({
    queryKey: ["screen", "indexers", ""],
    queryFn: ({ signal }) => get("/api/v1/indexers", signal),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const runtime = useQuery({
    queryKey: ["runtime"],
    queryFn: ({ signal }) => get("/api/v1/runtime", signal),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const observation = record(pipeline.data);
  const data = record(observation.data);
  const workers =
    runtime.data?.schemaVersion === 1
      ? runtime.data.sources.workers
      : undefined;
  const worker = rows(record(workers?.data).items)[0];
  const metrics = record(worker?.data);
  const currentWorker =
    !runtime.isError &&
    (workers?.status === "ok" || workers?.status === "partial")
      ? worker?.state !== "stale" && recent(worker?.observedAt, 45_000)
      : false;
  const ready = currentWorker && metrics.ready === true;
  const waiting = currentWorker && metrics.ready === false;
  const title =
    pipeline.isError && !pipeline.data
      ? "Evidence unavailable"
      : waiting
        ? "Waiting on a dependency"
        : ready
          ? "Your index, in motion"
          : "Your index, at a glance";
  const description = waiting
    ? "The worker is reporting, but startup is not ready. Review provider admission and recovery below."
    : ready
      ? "Follow chain history into your catalogue and marketplace. Open a stage to see the work behind it."
      : "One view of indexing progress, provider admission and the work that needs your attention.";
  const diagnostics =
    focus === "database" || focus === "failures" ? focus : null;
  const focusedNavigation = useRef("");
  useEffect(() => {
    const navigation = `${focus}:${location.hash}`;
    const previous = focusedNavigation.current;
    focusedNavigation.current = navigation;
    // Search-param updates drop the URL fragment. Keep typing/tab focus in
    // place; only an actual section navigation should move it.
    if (
      previous === navigation ||
      (previous.startsWith(`${focus}:`) && !location.hash)
    )
      return;
    const params = new URLSearchParams(location.search);
    if (
      (diagnostics &&
        ["detail", "dbSession", "dbRelation"].some((key) => params.has(key))) ||
      (focus === "indexers" && params.has("node"))
    )
      return;
    const id = diagnostics
      ? "diagnostics"
      : focus === "providers"
        ? "providers"
        : location.hash === "#pipeline"
          ? "pipeline"
          : null;
    if (!id) return;
    const frame = requestAnimationFrame(() => {
      const section = document.getElementById(id);
      section?.scrollIntoView?.({ block: "start" });
      section
        ?.querySelector<HTMLElement>("h2, h1")
        ?.focus({ preventScroll: true });
    });
    return () => cancelAnimationFrame(frame);
  }, [focus, diagnostics, location.hash, location.search]);

  return (
    <div className="control-room">
      <section className="room-hero" aria-labelledby="room-title">
        <div>
          <div className="room-eyebrow">
            <span className="brand-orbit" aria-hidden="true" /> AGGRO PRO /
            OWNER WORKSPACE
          </div>
          <h1 id="room-title">
            {title}
            <span className="accent-period" aria-hidden="true">
              .
            </span>
          </h1>
          <p>{description}</p>
          <div className="hero-tags">
            <span>
              <ShieldCheck size={14} aria-hidden="true" /> Read only
            </span>
            <span>
              <Radio size={14} aria-hidden="true" /> Stored observations · 15s
              refresh
            </span>
          </div>
        </div>
        <div className="worker-summary">
          <div className="worker-summary-title">
            <Layers3 size={18} aria-hidden="true" />
            <span>Indexer worker</span>
          </div>
          <strong>
            {ready
              ? "Ready"
              : waiting
                ? "Startup pending"
                : "Readiness unknown"}
          </strong>
          <span
            className={`worker-signal ${ready ? "positive" : waiting ? "warning" : "muted"}`}
          >
            <span aria-hidden="true" />
            {currentWorker
              ? `Observed ${age(worker?.observedAt)}`
              : "No current process observation"}
          </span>
          <small>Process readiness; provider health is shown separately.</small>
        </div>
      </section>

      {pipeline.isError ? (
        <Notice alert>
          {pipeline.error.message}
          {pipeline.data ? (
            <small>
              Last loaded evidence is retained with its original sample time.
            </small>
          ) : null}
        </Notice>
      ) : null}
      <section
        id="pipeline"
        className="room-section"
        aria-labelledby="pipeline-heading"
      >
        <div className="section-heading">
          <div>
            <span className="section-number">01</span>
            <h2 id="pipeline-heading" tabIndex={-1}>
              Pipeline
            </h2>
            <p>From verified history to marketplace activity.</p>
          </div>
          {pipeline.data ? (
            <Freshness observation={pipeline.data} compact />
          ) : (
            <Badge status="unknown" />
          )}
        </div>
        <Pipeline observation={observation} loading={pipeline.isPending} />
      </section>

      <section
        id="providers"
        className="room-section"
        aria-labelledby="providers-heading"
      >
        <div className="section-heading">
          <div>
            <span className="section-number">02</span>
            <h2 id="providers-heading" tabIndex={-1}>
              Providers
            </h2>
            <p>See the admission state behind your data flow.</p>
          </div>
          <span className="section-label">Connections & recovery</span>
        </div>
        <ProviderFocus
          data={runtime.data}
          loading={runtime.isPending}
          error={runtime.error?.message}
        />
      </section>

      <section
        id="diagnostics"
        className="room-section"
        aria-labelledby="diagnostics-heading"
      >
        <div className="section-heading">
          <div>
            <span className="section-number">03</span>
            <h2 id="diagnostics-heading" tabIndex={-1}>
              Investigate
            </h2>
            <p>Deeper evidence, when you need it.</p>
          </div>
          <ArrowDown size={18} aria-hidden="true" />
        </div>
        <div className="diagnostic-launchers">
          <Link
            to={{
              pathname: "/failures",
              search: location.search,
              hash: "#diagnostics",
            }}
            aria-current={diagnostics === "failures" ? "page" : undefined}
          >
            <span className="launcher-icon">
              <TriangleAlert size={21} aria-hidden="true" />
            </span>
            <span>
              <strong>Failures & deferred work</strong>
              <small>
                {numeric(data.historyLagSlots) === null
                  ? "Inspect unresolved work and safe failure reasons"
                  : "Trace the jobs behind indexing gaps"}
              </small>
            </span>
            <ArrowUpRight size={18} aria-hidden="true" />
          </Link>
          <Link
            to={{
              pathname: "/database",
              search: location.search,
              hash: "#diagnostics",
            }}
            aria-current={diagnostics === "database" ? "page" : undefined}
          >
            <span className="launcher-icon">
              <Database size={21} aria-hidden="true" />
            </span>
            <span>
              <strong>Database & storage</strong>
              <small>Activity, growth, maintenance and durability</small>
            </span>
            <ArrowUpRight size={18} aria-hidden="true" />
          </Link>
        </div>
        {diagnostics ? (
          <div className="diagnostic-workspace">
            <Link
              className="text-link close-diagnostics"
              to="/indexers#diagnostics"
            >
              Close diagnostics
            </Link>
            <Diagnostics name={diagnostics} />
          </div>
        ) : null}
        <details className="runtime-details worker-disclosure">
          <summary>Worker & archive diagnostics</summary>
          <RuntimeEvidence
            data={runtime.data}
            view="indexers"
            error={runtime.error?.message}
          />
        </details>
      </section>
    </div>
  );
}

import { useEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useLocation } from "react-router";
import { Layers3 } from "lucide-react";
import { get } from "./api";
import { Badge, Freshness, Notice } from "./components";
import { age, recent, record, rows } from "./format";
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
      <header className="room-heading">
        <h1>Pipelines & providers</h1>
        <div
          className={`worker-status ${ready ? "positive" : waiting ? "warning" : "muted"}`}
        >
          <Layers3 size={15} aria-hidden="true" />
          <span>
            Worker ·{" "}
            <strong>
              {ready
                ? "Ready"
                : waiting
                  ? "Startup pending"
                  : "Readiness unknown"}
            </strong>
          </span>
          <small>
            {currentWorker
              ? `Observed ${age(worker?.observedAt)}`
              : "No current observation"}
          </small>
        </div>
      </header>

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
            <h2 id="pipeline-heading" tabIndex={-1}>
              Pipeline
            </h2>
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
            <h2 id="providers-heading" tabIndex={-1}>
              Providers
            </h2>
          </div>
        </div>
        <ProviderFocus
          data={runtime.data}
          loading={runtime.isPending}
          error={runtime.error?.message}
        />
      </section>

      {diagnostics ? (
        <section
          id="diagnostics"
          className="room-section"
          aria-label="Investigation tools"
        >
          <Link
            className="text-link close-diagnostics"
            to="/providers#providers"
          >
            Close diagnostics
          </Link>
          <Diagnostics name={diagnostics} />
        </section>
      ) : null}
      <details className="runtime-details worker-disclosure">
        <summary>Worker & archive diagnostics</summary>
        <RuntimeEvidence
          data={runtime.data}
          view="indexers"
          error={runtime.error?.message}
        />
      </details>
    </div>
  );
}

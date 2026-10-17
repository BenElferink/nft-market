"use client";

import { ErrorList } from "@/components/error-list";
import { OmittedNote, PollRegion } from "@/components/poll-region";
import { useUnauthorized } from "@/components/unauthorized";
import { PIPELINES, pipelineLabel, stateLabel } from "@/lib/labels";
import { navigate } from "@/lib/navigate";
import { parseErrors } from "@/lib/parse";
import { usePolledGet } from "@/lib/poll";
import { consoleHref, errorsPath } from "@/lib/routes";
import type { ErrorPage } from "@/lib/types";

export function ErrorsView({
  page,
  pipeline,
  state,
}: {
  page: ErrorPage;
  pipeline: string;
  state: string;
}) {
  const pipelineOptions = PIPELINES.some((item) => item === pipeline) || pipeline === ""
    ? PIPELINES
    : [...PIPELINES, pipeline];
  const stateOptions = state === "" || state === "retryable" || state === "parked" ? (["retryable", "parked"] as const) : (["retryable", "parked", state] as const);
  const emptyLabel = `No errors for ${pipeline ? pipelineLabel(pipeline) : "all pipelines"}, ${state ? stateLabel(state) : "all states"}.`;
  return (
    <div className="stack">
      <form
        method="get"
        action="/errors/"
        onSubmit={(event) => {
          event.preventDefault();
          const data = new FormData(event.currentTarget);
          navigate(consoleHref("/errors", { pipeline: String(data.get("pipeline") ?? ""), state: String(data.get("state") ?? "") }));
        }}
      >
        <fieldset className="filters">
          <legend>Error filters</legend>
          <label htmlFor="error-pipeline">
            Pipeline
            <select
              id="error-pipeline"
              name="pipeline"
              value={pipeline}
              onChange={(event) => navigate(consoleHref("/errors", { pipeline: event.target.value, state }))}
            >
              <option value="">All pipelines</option>
              {pipelineOptions.map((item) => (
                <option key={item} value={item}>
                  {pipelineLabel(item)}
                </option>
              ))}
            </select>
          </label>
          <label htmlFor="error-state">
            State
            <select
              id="error-state"
              name="state"
              value={state}
              onChange={(event) => navigate(consoleHref("/errors", { pipeline, state: event.target.value }))}
            >
              <option value="">All states</option>
              {stateOptions.map((item) => (
                <option key={item} value={item}>
                  {stateLabel(item)}
                </option>
              ))}
            </select>
          </label>
        </fieldset>
      </form>
      <OmittedNote count={page.omitted} />
      {page.errors == null ? (
        <p className="banner warn">Error list unavailable.</p>
      ) : (
        <ErrorList rows={page.errors} emptyLabel={emptyLabel} />
      )}
    </div>
  );
}

export function ErrorsRoute({ pipeline, state }: { pipeline: string; state: string }) {
  const page = usePolledGet(true, errorsPath(pipeline, state), parseErrors, useUnauthorized());
  return (
    <PollRegion snapshot={page} loadingLabel="Loading errors…">
      {(data) => <ErrorsView page={data} pipeline={pipeline} state={state} />}
    </PollRegion>
  );
}

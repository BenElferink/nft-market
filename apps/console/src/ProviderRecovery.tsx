import { DataContent, DataTable, Notice } from "./components";
import { record, rows } from "./format";

// The API projects a fixed collector contract. Select fields here as well so
// extra cache fields never become an accidental operator-facing payload dump.
export function readRecoveryData(value: unknown) {
  const data = record(value);
  const deferred = record(data.providerDeferredJobs);
  if (
    data.schemaVersion !== 1 ||
    data.scope !== "latest-100-episodes" ||
    typeof data.empty !== "boolean" ||
    typeof data.truncated !== "boolean" ||
    !Array.isArray(data.summary) ||
    !Array.isArray(data.episodes) ||
    data.episodeLimit !== 100 ||
    data.episodeDetailsLimit !== 20 ||
    data.attemptLimit !== 5 ||
    typeof deferred.observed !== "number" ||
    deferred.limit !== 100 ||
    typeof deferred.truncated !== "boolean"
  ) {
    return null;
  }
  return data;
}

export function ProviderRecovery({ value }: { value: unknown }) {
  const data = readRecoveryData(value);
  if (!data)
    return (
      <Notice>
        Recovery evidence is missing or invalid. Counts and retry deadlines
        remain unknown.
      </Notice>
    );
  const deferred = record(data.providerDeferredJobs);
  const episodes = rows(data.episodes).map((episode) => ({
    id: episode.id,
    network: episode.network,
    provider: episode.provider,
    state: episode.state,
    attempts: episode.attempts,
    lastFailureCode: episode.lastFailureCode,
    nextRetryDeadline: episode.nextRetryAt,
    escalatedAt: episode.escalatedAt,
    resolvedAt: episode.resolvedAt,
    createdAt: episode.createdAt,
    updatedAt: episode.updatedAt,
  }));
  const attempts = rows(data.episodes).flatMap((episode) =>
    rows(episode.recentAttempts).map((attempt) => ({
      episode: episode.id,
      startedAt: attempt.startedAt,
      finishedAt: attempt.finishedAt,
      outcomes: Array.isArray(attempt.outcomes)
        ? attempt.outcomes
            .filter((outcome): outcome is string => typeof outcome === "string")
            .join(", ") || "No outcome recorded"
        : null,
    })),
  );
  return (
    <>
      <p className="note">
        Recovery and provider-dependent jobs retry automatically using stored
        deadlines. Escalation needs attention; bounded automatic retries
        continue. This view cannot release a session or reset recovery.
      </p>
      <p className="note">
        Counts cover up to 100 retained Ogmios episodes, with active episodes
        first. Details show up to 20 episodes and five recent attempts each.
        Escalated episodes may also be connecting or retrying; those counts
        overlap.
      </p>
      {data.truncated ? (
        <Notice>
          This sample is truncated. Additional episodes, attempt history or
          deferred jobs remain outside the displayed limits.
        </Notice>
      ) : null}
      {data.empty ? (
        <p className="empty">
          No retained recovery episodes were observed in this sample. This does
          not establish provider health.
        </p>
      ) : null}
      <DataTable
        name="Sampled Ogmios recovery summary"
        data={data.summary}
        columns={[
          "network",
          "provider",
          "openEpisodes",
          "connecting",
          "retrying",
          "escalated",
          "resolved",
          "attempts",
        ]}
      />
      <DataContent
        data={{
          observedUnfinishedJobsWithProviderDeferral: deferred.observed,
          deferredJobSampleLimit: deferred.limit,
          deferredJobSampleTruncated: deferred.truncated,
          nextDeferredJobRetryDeadline: deferred.nextRetryAt,
        }}
      />
      <p className="note">
        This counts the first 100 unfinished jobs with a recorded provider
        deferral, including jobs currently locked by a worker. It does not
        establish that they are still waiting. Provider deferral preserves the
        deterministic failure retry budget; a stored deadline alone does not
        prove a worker is running.
      </p>
      <DataTable
        name="Automatic recovery episodes"
        data={episodes}
        columns={[
          "id",
          "network",
          "provider",
          "state",
          "attempts",
          "lastFailureCode",
          "nextRetryDeadline",
          "escalatedAt",
          "resolvedAt",
          "createdAt",
          "updatedAt",
        ]}
      />
      <details className="history-disclosure">
        <summary>Recent connection attempts</summary>
        <DataTable
          name="Recent automatic recovery attempts"
          data={attempts}
          columns={["episode", "startedAt", "finishedAt", "outcomes"]}
        />
      </details>
      <p className="note">
        Logical resolution does not prove physical session closure, provider
        accounting retirement, Free-plan eligibility or billing. Those claims
        remain unproved.
      </p>
    </>
  );
}

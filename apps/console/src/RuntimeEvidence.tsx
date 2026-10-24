import { Badge, DataContent, DataTable, Notice, Panel } from "./components";
import { age, format, label, record, rows, time } from "./format";
import type { ResponseFor } from "./api";

type Runtime = ResponseFor<"/api/v1/runtime">;
type View = "infrastructure" | "database" | "indexers" | "sources";
const titles: Record<string, string> = {
  workers: "Continuous workers",
  provider: "Provider admission",
  archive: "Evidence archive",
  capacity: "Capacity decisions & limits",
  cloudRun: "Cloud Run revisions",
  cloudSQL: "Cloud SQL configuration",
  cloudBackups: "Cloud SQL backup evidence",
  cloudRecovery: "Recovery window",
  cloudMetrics: "Native instance & disk samples",
  kubernetes: "Kubernetes history",
};
const views: Record<View, string[]> = {
  infrastructure: ["cloudRun", "cloudMetrics", "workers", "capacity"],
  database: ["cloudSQL", "cloudBackups", "cloudRecovery", "archive"],
  indexers: ["workers", "provider", "archive", "capacity"],
  sources: Object.keys(titles),
};
function SourceData({ name, value }: { name: string; value: unknown }) {
  const data = record(value);
  if (name === "workers") {
    const workers = rows(data.items).map((row) => {
      const metrics = record(row.data);
      const archive = record(metrics.archive);
      return {
        ...metrics,
        network: row.network,
        observedAt: row.observedAt,
        state: row.state,
        archiveEnabled: archive.enabled,
        archiveHealthy: archive.healthy,
        archiveFailures: archive.failures,
        archiveLastSuccess: archive.lastSuccess,
      };
    });
    return (
      <DataTable
        name="Continuous worker observations"
        data={workers}
        columns={["network", "state", "observedAt", "ready", "chainReady", "marketReady", "sourceLeaseLive", "thisSourceOwner", "sourceLeaseUntil", "cpuPercent", "goMemoryBytes", "sqlConnections", "sqlMaxConnections", "archiveEnabled", "archiveHealthy", "archiveFailures", "archiveLastSuccess"]}
      />
    );
  }
  if (name === "cloudRun") {
    const resources = rows(data.resources).map((row) => ({
      ...row,
      traffic: rows(row.traffic)
        .map((route) => `${format(route.revision)}: ${format(route.percent)}%`)
        .join(", ") || null,
    }));
    return (
      <DataTable
        name="Configured Cloud Run resources"
        data={resources}
        columns={["name", "kind", "state", "reconciling", "generation", "observedGeneration", "latestReadyRevision", "latestCreatedRevision", "minInstances", "maxInstances", "manualInstances", "traffic"]}
      />
    );
  }
  if (name === "cloudMetrics")
    return (
      <>
        <p className="note">{format(data.coverage)}</p>
        <DataTable name="Native instance and disk metric samples" data={data.items} columns={["resource", "revision", "metric", "state", "value", "observedAt"]} />
      </>
    );
  if (name === "provider")
    return (
      <>
        <p className="note">Cumulative attempted calls, messages and stream events are separate. Billing coefficients and periods remain unknown.</p>
        <DataTable name="Shared provider admission" data={data.items} columns={["network", "provider", "requests_admitted", "requests_rejected", "active_sessions", "waiting_sessions", "blocked_expired_sessions", "protocol_calls", "protocol_messages", "stream_events", "billing_known"]} />
      </>
    );
  if (name === "archive")
    return (
      <>
        <DataContent data={data.pending} />
        <p className="note">{format(data.coverage)}</p>
        <DataTable name="Bounded archive batch evidence" data={data.batches} columns={["network", "state", "attempts", "created_at", "verified_at", "failure_code"]} />
      </>
    );
  if (name === "cloudSQL")
    return (
      <>
        <p className="note">Configured storage auto-growth limits are guardrails. Cloud SQL critical maintenance can exceed them; they are not storage or billing ceilings.</p>
        <DataContent data={value} />
      </>
    );
  if (name === "capacity") {
    const decisions = rows(data.items).map((row) => ({
      ...row,
      configuredStorageGuardrailGiB: row.sql_storage_cap_gib,
      forecastUSD: typeof row.forecast_usd_micros === "number" ? row.forecast_usd_micros / 1_000_000 : null,
      evidence_gaps: Array.isArray(row.evidence_gaps)
        ? row.evidence_gaps.filter((item): item is string => typeof item === "string").join(", ") || "None recorded"
        : null,
      alertThresholdsUSD: Array.isArray(row.alert_thresholds_usd)
        ? row.alert_thresholds_usd.filter((item): item is number => typeof item === "number").join(", ") || null
        : null,
    }));
    return (
      <>
        <p className="note">Decisions and refusals are evidence. This console cannot resize or arm a controller.</p>
        <p className="note">The 500 GiB configured storage growth guardrail can be exceeded by Cloud SQL critical maintenance. It is not a guaranteed storage or billing ceiling.</p>
        <DataTable name="Capacity decisions and evidence gaps" data={decisions} columns={["observed_at", "action", "reason", "status", "current_workers", "desired_workers", "current_tier", "desired_tier", "worker_min", "worker_max", "configuredStorageGuardrailGiB", "metrics_age_seconds", "cost_age_seconds", "forecastUSD", "alertThresholdsUSD", "armed", "dry_run", "evidence_gaps"]} />
      </>
    );
  }
  return <DataContent data={value} />;
}

export function RuntimeEvidence({ data, view, collect, collecting = false, error }: {
  data: Runtime | undefined;
  view: View;
  collect: () => void;
  collecting?: boolean;
  error?: string;
}) {
  if (!data || data.schemaVersion !== 1) return error ? <Notice alert>{error}</Notice> : null;
  const managed = data.platform === "cloud-run";
  const names = views[view].filter((name) => managed || !name.startsWith("cloud"));
  return (
    <div className="runtime-evidence">
    <Panel title={managed ? "Managed runtime evidence" : "Worker & capacity evidence"} extra={<span className="chip">Read only</span>}>
      <p className="note">SQL observations continue with indexing while request services sleep. {managed ? "Native cloud evidence is collected on your request; source times remain visible." : "Cloud Run is not the selected runtime."}</p>
      {managed ? <button className="text-link" onClick={collect} disabled={collecting} aria-busy={collecting}>{collecting ? "Collecting native evidence…" : "Collect platform evidence"}</button> : null}
      {error ? <Notice alert>{error}</Notice> : null}
      {collecting ? <p role="status">Reading bounded native sources…</p> : null}
    </Panel>
    {names.map((name) => {
      const source = data.sources[name];
      if (!source) return null;
      return <Panel key={name} title={titles[name] ?? label(name)} extra={<Badge status={source.status} />}>
        <div className="runtime-source-clock">
          <span>{source.source}</span>
          <span title={time(source.sampledAt)}>Observed {age(source.sampledAt)}</span>
          <span title={time(source.checkedAt)}>Checked {age(source.checkedAt)}</span>
        </div>
        {source.reason ? <p className="note">{source.reason}</p> : null}
        {source.status === "stale" ? <Notice>Historical values below have not been verified as current.</Notice> : null}
        {source.data === null ? <p className="empty">This source has no current evidence. Values remain unknown.</p> : <SourceData name={name} value={source.data} />}
      </Panel>;
    })}
    </div>
  );
}

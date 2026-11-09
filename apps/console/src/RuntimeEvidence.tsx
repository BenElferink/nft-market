import { Badge, DataContent, DataTable, Notice, Panel } from "./components";
import { age, format, label, record, rows, time } from "./format";
import type { ResponseFor } from "./api";
import { ProviderRecovery } from "./ProviderRecovery";

type Runtime = ResponseFor<"/api/v1/runtime">;
type RuntimeSource = Runtime["sources"][string];
type View = "infrastructure" | "database" | "indexers" | "sources";
const titles: Record<string, string> = {
  workers: "Broker process samples",
  provider: "Provider admission",
  providerRecovery: "Automatic Ogmios recovery",
  archive: "Evidence archive",
  activation: "Trading activation boundary",
  renderPlatform: "Render platform evidence",
  renderRecovery: "Render recovery evidence",
};
const renderViews: Record<View, string[]> = {
  infrastructure: ["workers", "activation", "renderPlatform"],
  database: ["renderRecovery", "archive"],
  indexers: [
    "activation",
    "workers",
    "provider",
    "providerRecovery",
    "archive",
  ],
  sources: [
    "activation",
    "renderPlatform",
    "renderRecovery",
    "workers",
    "provider",
    "providerRecovery",
    "archive",
  ],
};
function SourceData({ name, source }: { name: string; source: RuntimeSource }) {
  const value = source.data;
  if (name === "providerRecovery") return <ProviderRecovery value={value} />;
  const data = record(value);
  if (name === "activation")
    return (
      <>
        <DataContent
          data={{
            consoleActivationSetting:
              data.consoleMarketIsLive === false
                ? "Disabled"
                : data.consoleMarketIsLive === true
                  ? "Enabled"
                  : "Unknown",
            operatorActivationControls: "Unavailable in this console",
            apiEnforcement: "Unknown",
            brokerEnforcement: "Unknown",
            authorizerEnforcement: "Unknown",
          }}
        />
        <p className="note">
          The console setting defaults to disabled. It does not prove the
          deployed API, broker or authorizer settings. Each service enforces
          activation independently; signing, submission and registry actions
          require separate authorization.
        </p>
      </>
    );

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
      <>
        <p className="note">
          At most five retained broker process observations. These are process
          memory, CPU and SQL pool values, not Render service totals. A live
          lease alone does not prove running or healthy ingestion.
        </p>
        <DataTable
          name="Broker process observations"
          data={workers}
          columns={[
            "network",
            "state",
            "observedAt",
            "ready",
            "sourceLeaseLive",
            "cpuPercent",
            "goMemoryBytes",
            "sqlConnections",
            "sqlMaxConnections",
          ]}
        />
        <details className="runtime-details">
          <summary>Readiness, lease and archive details</summary>
          <DataTable
            name="Broker readiness details"
            data={workers}
            columns={[
              "network",
              "state",
              "observedAt",
              "chainReady",
              "marketReady",
              "thisSourceOwner",
              "sourceLeaseUntil",
              "archiveEnabled",
              "archiveHealthy",
              "archiveFailures",
              "archiveLastSuccess",
            ]}
          />
        </details>
      </>
    );
  }
  if (name === "provider")
    return (
      <>
        <p className="note">
          Cumulative attempted calls, messages and stream events are separate.
          Billing coefficients and periods remain unknown.
        </p>
        <DataTable
          name="Shared provider admission"
          data={data.items}
          columns={[
            "network",
            "provider",
            "requests_admitted",
            "requests_rejected",
            "active_sessions",
            "waiting_sessions",
            "blocked_expired_sessions",
            "protocol_calls",
            "protocol_messages",
            "stream_events",
            "billing_known",
          ]}
        />
      </>
    );
  if (name === "archive")
    return (
      <>
        <DataContent data={data.pending} />
        <p className="note">{format(data.coverage)}</p>
        <DataTable
          name="Bounded archive batch evidence"
          data={data.batches}
          columns={[
            "network",
            "state",
            "attempts",
            "created_at",
            "verified_at",
            "failure_code",
          ]}
        />
      </>
    );
  return <DataContent data={value} />;
}

export function RuntimeEvidence({
  data,
  view,
  error,
}: {
  data: Runtime | undefined;
  view: View;
  error?: string;
}) {
  if (!data || data.schemaVersion !== 1)
    return error ? <Notice alert>{error}</Notice> : null;
  const names = renderViews[view];
  return (
    <div className="runtime-evidence">
      {view === "infrastructure" || view === "sources" ? (
        <Panel
          title="Render runtime evidence"
          extra={<span className="chip">SQL only</span>}
        >
          <p className="note">
            The private broker collects SQL observations independently of
            visitors. This console has no platform management access; native
            configuration, backups and recovery remain unknown until separately
            verified.
          </p>
          {error ? <Notice alert>{error}</Notice> : null}
        </Panel>
      ) : null}
      {error && view !== "infrastructure" && view !== "sources" ? (
        <Notice alert>{error}</Notice>
      ) : null}
      {names.map((name) => {
        const source = data.sources[name];
        if (!source)
          return name === "providerRecovery" ? (
            <Panel
              key={name}
              title={titles[name]}
              extra={<Badge status="unknown" />}
            >
              <p className="empty">
                Recovery evidence has not been collected by this runtime. Values
                remain unknown.
              </p>
            </Panel>
          ) : null;
        return (
          <Panel
            key={name}
            title={titles[name] ?? label(name)}
            extra={<Badge status={source.status} />}
          >
            <div className="runtime-source-clock">
              <span>{source.source}</span>
              <span title={time(source.sampledAt)}>
                Observed {age(source.sampledAt)}
              </span>
              <span title={time(source.checkedAt)}>
                Checked {age(source.checkedAt)}
              </span>
            </div>
            {source.reason ? <p className="note">{source.reason}</p> : null}
            {source.status === "stale" ? (
              <Notice>
                Historical values below have not been verified as current.
              </Notice>
            ) : null}
            {source.data === null ? (
              <p className="empty">
                This source has no current evidence. Values remain unknown.
              </p>
            ) : (
              <SourceData name={name} source={source} />
            )}
          </Panel>
        );
      })}
    </div>
  );
}

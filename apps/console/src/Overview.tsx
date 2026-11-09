import { Link } from "react-router";
import { ArrowUpRight } from "lucide-react";
import type { ResponseFor } from "./api";
import { Badge, Metric, Notice, Panel } from "./components";
import { age, format, numeric, record, rows } from "./format";

function total(value: unknown, key: string) {
  if (!Array.isArray(value) || !value.length) return null;
  const values = rows(value).map((row) => numeric(row[key]));
  return values.every((value) => value !== null)
    ? values.reduce<number>((sum, value) => sum + (value ?? 0), 0)
    : null;
}

export function Overview({
  observation,
  runtime,
  runtimeError,
  runtimeLoading = false,
}: {
  observation: unknown;
  runtime: ResponseFor<"/api/v1/runtime"> | undefined;
  runtimeError?: string;
  runtimeLoading?: boolean;
}) {
  const source = record(observation);
  const data = record(source.data);
  const workers = runtime?.sources.workers;
  const worker = rows(record(workers?.data).items)[0];
  const metrics = record(worker?.data);
  return (
    <div className="overview-workspace">
      {source.status === "stale" || source.status === "unavailable" ? (
        <Notice>
          Indexing values below are retained evidence, not current progress.
          Check their sample time.
        </Notice>
      ) : null}
      <div className="overview-metrics">
        <Metric
          title="History covered through"
          value={data.historyCoveredSlot}
          hint="Stored coverage in slots; not proof of catch-up"
        />
        <Metric
          title="Ready queue work"
          value={total(data.queues, "ready")}
          hint="Ready jobs in the sampled queues"
        />
        <Metric
          title="Catalog policies"
          value={total(data.catalog, "policies")}
          hint="Stored catalog records; not global chain supply"
        />
        <Metric
          title="Parked queue failures"
          value={total(data.queues, "parkedFailures")}
          hint="Sampled queue failures awaiting attention"
        />
      </div>
      <div className="overview-columns">
        <Panel
          title="Indexing progress"
          extra={<Badge status={source.status} />}
        >
          <p className="note">
            The broker accepts chain history, builds the catalog, and projects
            marketplace activity. Progress and data coverage stay separate.
          </p>
          <dl className="data-grid">
            <div>
              <dt>Accepted history slot</dt>
              <dd>{format(data.historyAcceptedSlot)}</dd>
            </div>
            <div>
              <dt>Projected chain slot</dt>
              <dd>{format(data.chainSlot)}</dd>
            </div>
            <div>
              <dt>Distance to stable target</dt>
              <dd>{format(data.historyLagSlots)} slots</dd>
            </div>
            <div>
              <dt>Pipeline sample</dt>
              <dd>{age(source.sampledAt)}</dd>
            </div>
          </dl>
          <p className="note">
            A missing live tip leaves distance unknown. Opening this page does
            not contact a chain provider.
          </p>
          <Link className="text-link" to="/indexers">
            Inspect pipeline <ArrowUpRight size={13} aria-hidden="true" />
          </Link>
        </Panel>
        <Panel
          title="Broker observation"
          extra={<Badge status={workers?.status} />}
        >
          {runtimeError ? <Notice alert>{runtimeError}</Notice> : null}
          {workers?.reason ? <p className="note">{workers.reason}</p> : null}
          {runtimeLoading ? (
            <Notice>Reading broker evidence…</Notice>
          ) : worker ? (
            <>
              <p className="note">
                Latest retained process sample · {age(worker.observedAt)}.
                Process values do not measure the whole Render service.
              </p>
              {workers?.status === "stale" ? (
                <Notice>
                  This broker sample is historical. It does not establish
                  current readiness.
                </Notice>
              ) : null}
              <dl className="data-grid">
                <div>
                  <dt>Observed readiness</dt>
                  <dd>{format(metrics.ready)}</dd>
                </div>
                <div>
                  <dt>Source lease live at read</dt>
                  <dd>{format(metrics.sourceLeaseLive)}</dd>
                </div>
                <div>
                  <dt>Go memory</dt>
                  <dd>{format(metrics.goMemoryBytes, "goMemoryBytes")}</dd>
                </div>
                <div>
                  <dt>SQL pool connections</dt>
                  <dd>
                    {format(metrics.sqlConnections)} /{" "}
                    {format(metrics.sqlMaxConnections)}
                  </dd>
                </div>
              </dl>
            </>
          ) : (
            <p className="empty">
              No broker process sample is available. Standby and request-only
              operation cannot be inferred from its absence.
            </p>
          )}
          <Link className="text-link" to="/infrastructure">
            Inspect Render runtime <ArrowUpRight size={13} aria-hidden="true" />
          </Link>
        </Panel>
      </div>
      <Panel title="Investigate the system">
        <div className="overview-destinations">
          <Link to="/database">
            <strong>Database</strong>
            <span>SQL activity, logical storage and maintenance</span>
            <ArrowUpRight size={16} aria-hidden="true" />
          </Link>
          <Link to="/failures">
            <strong>Failures</strong>
            <span>Unresolved jobs, safe reasons and retry evidence</span>
            <ArrowUpRight size={16} aria-hidden="true" />
          </Link>
          <Link to="/sources">
            <strong>Sources</strong>
            <span>Sample freshness and retained coverage</span>
            <ArrowUpRight size={16} aria-hidden="true" />
          </Link>
        </div>
      </Panel>
      <p className="note">
        Stored SQL evidence only. Native service health, allocated disk, backup
        recovery and actual spend are not measured here. No telemetry
        integration is required.
      </p>
    </div>
  );
}

const services = [
  ["nft-market-api", "Web service", "Public marketplace API"],
  [
    "nft-market-broker",
    "Private service",
    "Provider requests, ingestion and SQL observations",
  ],
  [
    "nft-market-authorizer",
    "Private service",
    "Independent fee authorization boundary",
  ],
  [
    "nft-market-console",
    "Web service",
    "Owner UI and read-only operational views",
  ],
  ["nft-market-backup", "Cron job", "Scheduled database and object backup"],
  [
    "PostgreSQL",
    "Managed database",
    "Catalog, application state and observations",
  ],
] as const;

export function RenderLayout() {
  return (
    <Panel
      title="Render service layout"
      extra={<span className="chip">Deployment model</span>}
    >
      <p className="note">
        Roles from the repository’s deployment configuration. This is a service
        map, with no live status or instance inventory.
      </p>
      <div className="service-layout">
        {services.map(([name, kind, purpose]) => (
          <article key={name}>
            <span className="eyebrow">{kind}</span>
            <h3>{name}</h3>
            <p>{purpose}</p>
          </article>
        ))}
      </div>
      <p className="note">
        The storefront stays on Vercel; evidence, media and independent backups
        use S3. SQL observations cannot establish their availability.
      </p>
      <a
        className="text-link"
        href="https://dashboard.render.com"
        target="_blank"
        rel="noopener noreferrer"
      >
        Open Render dashboard <ArrowUpRight size={13} aria-hidden="true" />
      </a>
      <p className="note">
        Use the existing dashboard for native metrics, deployments, logs and
        billing. This console has no Render API token, telemetry exporter or
        remote-write integration.
      </p>
    </Panel>
  );
}

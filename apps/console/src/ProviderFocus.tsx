import { useState } from "react";
import {
  ArrowDownToLine,
  ArrowUpRight,
  Cable,
  CheckCheck,
  Clock3,
  Radio,
  ShieldAlert,
} from "lucide-react";
import type { ResponseFor } from "./api";
import { Badge, Notice } from "./components";
import { age, format, numeric, recent, record, rows, time } from "./format";
import { readRecoveryData } from "./ProviderRecovery";
import { RuntimeEvidence } from "./RuntimeEvidence";

const providers = [
  {
    key: "ogmios",
    name: "Ogmios",
    purpose: "Node confirmation",
    detail: "Network identity & chain proofs",
    icon: Radio,
  },
  {
    key: "utxorpc",
    name: "UTxORPC",
    purpose: "Chain stream",
    detail: "Native block ingestion",
    icon: ArrowDownToLine,
  },
  {
    key: "kupo",
    name: "Kupo",
    purpose: "Indexed lookups",
    detail: "Bounded ledger queries",
    icon: Cable,
  },
] as const;
type Runtime = ResponseFor<"/api/v1/runtime">;

function aggregate(items: unknown, key: string): number | null {
  if (!Array.isArray(items)) return null;
  const values = rows(items).map((row) => numeric(row[key]));
  return values.every((v) => v !== null && v >= 0)
    ? values.reduce<number>((total, v) => total + (v ?? 0), 0)
    : null;
}

export function ProviderFocus({
  data,
  loading = false,
  error,
}: {
  data: Runtime | undefined;
  loading?: boolean;
  error?: string;
}) {
  const [network, setNetwork] = useState("mainnet");
  const valid = data?.schemaVersion === 1;
  const source = valid ? data.sources.provider : undefined;
  const recovery = valid ? data.sources.providerRecovery : undefined;
  const items = rows(record(source?.data).items);
  const recoveryData =
    recovery?.status === "unavailable"
      ? null
      : readRecoveryData(recovery?.data);
  const networks = [
    ...new Set([
      "mainnet",
      ...[...items, ...rows(recoveryData?.summary)]
        .map((item) => item.network)
        .filter((value): value is string => typeof value === "string"),
    ]),
  ];
  const summaries = recoveryData
    ? rows(recoveryData.summary).filter((row) => row.network === network)
    : undefined;
  const emptyRecovery = recoveryData?.empty === true;
  const recoveryCount = (key: string) =>
    summaries?.length || emptyRecovery ? aggregate(summaries ?? [], key) : null;
  const activeRecovery = recoveryCount("openEpisodes");
  const historical =
    recovery?.status === "stale" ||
    (recovery?.status === "partial" && /historical/i.test(recovery.reason)) ||
    (recoveryData !== null &&
      (!!error || !recent(recovery?.sampledAt, 120_000)));
  const escalated = recoveryCount("escalated");
  const recovered =
    recovery?.status === "ok" && !historical && activeRecovery === 0;
  return (
    <div className="provider-workspace">
      {error ? (
        <Notice alert>
          {error}
          {data ? (
            <small>Source timestamps below remain unchanged.</small>
          ) : null}
        </Notice>
      ) : null}
      {loading && !data ? (
        <Notice>Loading provider observations…</Notice>
      ) : null}
      <div className="provider-toolbar">
        <span className="source-caption">
          <Clock3 size={14} aria-hidden="true" />
          {source?.sampledAt
            ? `Admission observed ${age(source.sampledAt)}`
            : "No admission observation"}
        </span>
        <label>
          Network
          <select
            aria-label="Provider network"
            value={network}
            onChange={(event) => setNetwork(event.target.value)}
          >
            {networks.map((value) => (
              <option key={value}>{value}</option>
            ))}
          </select>
        </label>
      </div>
      <div className="provider-grid">
        {providers.map(({ key, name, purpose, detail, icon: Icon }) => {
          const row = items.find(
            (item) => item.provider === key && item.network === network,
          );
          const observed =
            source?.data !== null &&
            ["ok", "partial", "stale"].includes(source?.status ?? "") &&
            row !== undefined;
          const active = observed ? numeric(row.active_sessions) : null;
          const waiting = observed ? numeric(row.waiting_sessions) : null;
          const blocked = observed
            ? numeric(row.blocked_expired_sessions)
            : null;
          const state = !observed
            ? "unknown"
            : source?.status === "stale" ||
                !!error ||
                !recent(source?.sampledAt, 45_000)
              ? "stale"
              : (blocked ?? 0) > 0
                ? "waiting"
                : (waiting ?? 0) > 0
                  ? "pending"
                  : "observed";
          const stateText =
            state === "waiting"
              ? "recovery pending"
              : state === "pending"
                ? "waiting turn"
                : state === "observed"
                  ? "observed"
                  : state === "stale"
                    ? "historical"
                    : "unknown";
          return (
            <article
              className={`provider-card provider-${key}`}
              key={key}
              aria-label={`${name} admission`}
            >
              <div className="provider-card-head">
                <span className="provider-icon">
                  <Icon size={22} aria-hidden="true" />
                </span>
                <Badge status={stateText} />
              </div>
              <h3>{name}</h3>
              <span className="provider-purpose">{purpose}</span>
              <p>{detail}</p>
              {key !== "kupo" ? (
                <div
                  className="connection-lanes"
                  aria-label={`${name} session counts`}
                >
                  <div
                    className={active && state !== "stale" ? "lane-active" : ""}
                  >
                    <span aria-hidden="true" />
                    <strong className={active === null ? "unknown-count" : ""}>
                      {format(active)}
                    </strong>
                    <small>Active</small>
                  </div>
                  <div className={waiting ? "lane-waiting" : ""}>
                    <span aria-hidden="true" />
                    <strong className={waiting === null ? "unknown-count" : ""}>
                      {format(waiting)}
                    </strong>
                    <small>Waiting</small>
                  </div>
                  <div className={blocked ? "lane-blocked" : ""}>
                    <span aria-hidden="true" />
                    <strong className={blocked === null ? "unknown-count" : ""}>
                      {format(blocked)}
                    </strong>
                    <small>Fenced</small>
                  </div>
                </div>
              ) : (
                <div className="request-count">
                  <strong>
                    {format(observed ? numeric(row.requests_admitted) : null)}
                  </strong>
                  <span>requests admitted</span>
                  <small>Session counts do not apply to unary lookups.</small>
                </div>
              )}
              <div className="provider-totals">
                <span>
                  <strong>
                    {format(observed ? numeric(row.protocol_calls) : null)}
                  </strong>{" "}
                  protocol calls
                </span>
                <span>
                  <strong>
                    {format(observed ? numeric(row.stream_events) : null)}
                  </strong>{" "}
                  stream events
                </span>
              </div>
              <small className="admission-boundary">
                {state === "unknown"
                  ? "No matching observation; counts stay unknown."
                  : state === "stale"
                    ? "Historical counts; current admission is unknown."
                    : "Admission evidence; provider health is unverified."}
              </small>
            </article>
          );
        })}
      </div>
      <section
        className={`recovery-overview ${activeRecovery ? "has-recovery" : ""}`}
        aria-labelledby="recovery-overview-heading"
      >
        <div className="recovery-overview-copy">
          <span className="recovery-icon">
            {activeRecovery === null ||
            historical ||
            (!recovered && !activeRecovery) ? (
              <Clock3 size={22} aria-hidden="true" />
            ) : activeRecovery ? (
              <ShieldAlert size={22} aria-hidden="true" />
            ) : (
              <CheckCheck size={22} aria-hidden="true" />
            )}
          </span>
          <div>
            <h3 id="recovery-overview-heading">
              {(escalated ?? 0) > 0
                ? "Recovery needs attention"
                : "Automatic recovery"}
            </h3>
            <p>
              {historical
                ? "Historical sample. Current recovery remains unverified."
                : activeRecovery === null
                  ? "Recovery has no valid observation for this network."
                  : (escalated ?? 0) > 0
                    ? "Escalated episodes need attention. Bounded automatic retries continue."
                    : activeRecovery > 0
                      ? "Recovery is pending. Stored deadlines coordinate automatic retries."
                      : "No open episodes in this retained sample."}
            </p>
            {recovery?.reason ? (
              <p className="recovery-source-reason">{recovery.reason}</p>
            ) : null}
            <small title={time(recovery?.sampledAt)}>
              Observed {age(recovery?.sampledAt)} · Counts cover retained
              episodes, not global provider health.
            </small>
          </div>
        </div>
        <dl className="recovery-stats">
          {[
            { label: "Open", count: activeRecovery },
            { label: "Retrying", count: recoveryCount("retrying") },
            { label: "Escalated", count: escalated },
            { label: "Resolved", count: recoveryCount("resolved") },
          ].map((item) => (
            <div key={item.label}>
              <dt>{item.label}</dt>
              <dd className={item.count === null ? "unknown-count" : ""}>
                {format(item.count)}
              </dd>
            </div>
          ))}
        </dl>
      </section>
      <details className="provider-details runtime-details">
        <summary>
          Admission counters & recovery details{" "}
          <ArrowUpRight size={14} aria-hidden="true" />
        </summary>
        <RuntimeEvidence data={data} view="providers" />
      </details>
      <p className="provider-boundary">
        Calls, sessions and events are separate counters. These observations do
        not establish billing, remaining quota or remote session closure.
      </p>
    </div>
  );
}

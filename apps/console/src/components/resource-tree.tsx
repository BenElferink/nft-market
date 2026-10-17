"use client";

import { useState } from "react";
import { UsageBar } from "@/components/usage-bar";
import { isCovered } from "@/lib/coverage";
import { formatBytes, formatCount, formatCpu } from "@/lib/format";
import type { NamespaceResource } from "@/lib/types";

export function ResourceTree({
  namespaces,
  metricsCoverage,
}: {
  namespaces: NamespaceResource[] | null;
  metricsCoverage: string | null;
}) {
  const [collapsed, setCollapsed] = useState<Readonly<Record<string, boolean>>>({});
  const covered = isCovered(metricsCoverage);

  if (namespaces == null) return <p className="banner warn">Namespace list unavailable.</p>;
  if (namespaces.length === 0) return <p>No namespaces reported.</p>;

  return (
    <div className="hierarchy">
      {namespaces.map((namespace, namespaceIndex) => (
        <section key={`${namespace.name}-${namespaceIndex}`} className="resource" aria-labelledby={`ns-${namespaceIndex}`}>
          <h2 id={`ns-${namespaceIndex}`}>Namespace {namespace.name}</h2>
          <dl className="kv">
            <dt>CPU</dt>
            <dd>{formatCpu(covered ? namespace.cpuMillis : null)}</dd>
            <dt>Memory</dt>
            <dd>{formatBytes(covered ? namespace.memoryBytes : null)}</dd>
          </dl>
          {namespace.deployments == null ? <p className="banner warn">Deployment list unavailable.</p> : null}
          {namespace.deployments != null && namespace.deployments.length === 0 ? <p>No deployments reported.</p> : null}
          {namespace.deployments?.map((deployment, deploymentIndex) => {
            const key = `${namespaceIndex}-${deploymentIndex}`;
            const isCollapsed = collapsed[key] === true;
            const panelId = `pods-${key}`;
            return (
              <section key={key} className="resource" aria-labelledby={`dep-${key}`}>
                <div className="row">
                  <h3 id={`dep-${key}`}>Deployment {deployment.name}</h3>
                  <button
                    type="button"
                    aria-expanded={!isCollapsed}
                    aria-controls={panelId}
                    onClick={() => setCollapsed((current) => ({ ...current, [key]: !current[key] }))}
                  >
                    {isCollapsed ? `Show pods for ${deployment.name}` : `Hide pods for ${deployment.name}`}
                  </button>
                </div>
                <p>
                  Replicas {formatCount(deployment.ready)} ready of {formatCount(deployment.replicas)}
                </p>
                <UsageBar label={`${deployment.name} CPU`} used={deployment.cpuMillis} request={deployment.cpuRequestMillis} format={formatCpu} covered={covered} />
                <UsageBar label={`${deployment.name} memory`} used={deployment.memoryBytes} request={deployment.memoryRequestBytes} format={formatBytes} covered={covered} />
                {isCollapsed ? null : (
                  <div id={panelId} className="stack">
                    {deployment.pods == null ? <p className="banner warn">Pod list unavailable.</p> : null}
                    {deployment.pods != null && deployment.pods.length === 0 ? <p>No pods reported.</p> : null}
                    {deployment.pods?.map((pod, podIndex) => (
                      <section key={`${pod.name}-${podIndex}`} className="resource" aria-labelledby={`pod-${key}-${podIndex}`}>
                        <h4 id={`pod-${key}-${podIndex}`}>Pod {pod.name}</h4>
                        <p>{pod.ready === true ? "Ready" : pod.ready === false ? "Not ready" : "Readiness unknown"}</p>
                        <UsageBar label={`${pod.name} CPU`} used={pod.cpuMillis} request={pod.cpuRequestMillis} format={formatCpu} covered={covered} />
                        <UsageBar label={`${pod.name} memory`} used={pod.memoryBytes} request={pod.memoryRequestBytes} format={formatBytes} covered={covered} />
                      </section>
                    ))}
                  </div>
                )}
              </section>
            );
          })}
        </section>
      ))}
    </div>
  );
}

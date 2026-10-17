import { ConsoleLink } from "@/components/console-link";
import { dateTimeAttr, formatTime } from "@/lib/format";
import { errorRowState, pipelineLabel } from "@/lib/labels";
import { marketHref, policyHref } from "@/lib/routes";
import type { IndexerErrorRow } from "@/lib/types";

export function ErrorList({ rows, emptyLabel }: { rows: IndexerErrorRow[]; emptyLabel: string }) {
  if (rows.length === 0) return <p>{emptyLabel}</p>;
  return (
    <ol className="stack">
      {rows.map((row, index) => {
        const policyLink = row.policy ? policyHref(row.policy) : null;
        const addressLink = row.address ? marketHref(row.address) : null;
        return (
          <li key={`${row.pipeline ?? "pipeline"}-${row.failedAt ?? "time"}-${index}`} className="panel">
            <p>{errorRowState(row)}</p>
            <dl className="kv">
              <dt>Pipeline</dt>
              <dd>{row.pipeline ? pipelineLabel(row.pipeline) : "Unknown"}</dd>
              <dt>Source</dt>
              <dd>{row.source ?? "Unknown"}</dd>
              <dt>Entity</dt>
              <dd>{row.entityType ?? "Unknown"}</dd>
              <dt>Policy</dt>
              <dd>
                {row.policy ? (
                  policyLink ? (
                    <ConsoleLink href={policyLink}>{row.policy}</ConsoleLink>
                  ) : (
                    row.policy
                  )
                ) : (
                  "Unknown"
                )}
              </dd>
              <dt>Address</dt>
              <dd className="break-all">
                {row.address ? (
                  addressLink ? (
                    <ConsoleLink href={addressLink}>{row.address}</ConsoleLink>
                  ) : (
                    row.address
                  )
                ) : (
                  "Unknown"
                )}
              </dd>
              <dt>Failed</dt>
              <dd>
                {row.failedAt ? <time dateTime={dateTimeAttr(row.failedAt)}>{formatTime(row.failedAt)}</time> : "Unknown"}
              </dd>
            </dl>
            <p className="break-all">{row.message ?? "No message reported."}</p>
          </li>
        );
      })}
    </ol>
  );
}

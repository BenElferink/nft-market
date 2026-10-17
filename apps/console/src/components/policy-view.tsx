"use client";

import { ConsoleLink } from "@/components/console-link";
import { ErrorList } from "@/components/error-list";
import { OmittedNote, PollRegion } from "@/components/poll-region";
import { useUnauthorized } from "@/components/unauthorized";
import { WindowList } from "@/components/window-list";
import { parsePolicyDetail } from "@/lib/parse";
import { usePolledGet } from "@/lib/poll";
import { policyApiPath } from "@/lib/routes";
import type { PolicyDetail } from "@/lib/types";

export function PolicyView({ detail }: { detail: PolicyDetail }) {
  return (
    <div className="stack">
      <p>
        <ConsoleLink href="/indexers/">All indexers</ConsoleLink>
      </p>
      <OmittedNote count={detail.omitted} />
      <section className="stack" aria-labelledby="policy-windows">
        <h2 id="policy-windows">Windows and pending assets</h2>
        {detail.windows == null ? (
          <p className="banner warn">Window list unavailable.</p>
        ) : (
          <WindowList windows={detail.windows} emptyLabel="No open windows for this policy." />
        )}
      </section>
      <section className="stack" aria-labelledby="policy-errors">
        <h2 id="policy-errors">Errors</h2>
        {detail.errors == null ? (
          <p className="banner warn">Error list unavailable.</p>
        ) : (
          <ErrorList rows={detail.errors} emptyLabel="No errors on this policy." />
        )}
      </section>
    </div>
  );
}

export function PolicyRoute({ policy }: { policy: string }) {
  const path = policyApiPath(policy);
  const detail = usePolledGet(path != null, path, parsePolicyDetail, useUnauthorized());
  if (path == null) return <p role="alert">This policy id cannot be requested.</p>;
  return (
    <PollRegion snapshot={detail} loadingLabel="Loading policy…">
      {(data) => <PolicyView detail={data} />}
    </PollRegion>
  );
}

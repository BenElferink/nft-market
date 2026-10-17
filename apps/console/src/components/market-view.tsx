"use client";

import { ConsoleLink } from "@/components/console-link";
import { ErrorList } from "@/components/error-list";
import { Meter } from "@/components/meter";
import { OmittedNote, PollRegion } from "@/components/poll-region";
import { useUnauthorized } from "@/components/unauthorized";
import { WindowList } from "@/components/window-list";
import { streamFraction } from "@/lib/coverage";
import { formatCount, formatPercent } from "@/lib/format";
import { parseMarketDetail } from "@/lib/parse";
import { usePolledGet } from "@/lib/poll";
import { marketApiPath } from "@/lib/routes";
import type { MarketDetail } from "@/lib/types";

export function MarketView({ detail }: { detail: MarketDetail }) {
  const created = streamFraction(detail.createdSlot, detail.tipSlot);
  const spent = streamFraction(detail.spentSlot, detail.tipSlot);
  return (
    <div className="stack">
      <p>
        <ConsoleLink href="/indexers/">All indexers</ConsoleLink>
      </p>
      <OmittedNote count={detail.omitted} />
      <section className="panel" aria-labelledby="stream-progress">
        <h2 id="stream-progress">Stream progress</h2>
        <dl className="kv">
          <dt>Created slot</dt>
          <dd>{formatCount(detail.createdSlot)}</dd>
          <dt>Spent slot</dt>
          <dd>{formatCount(detail.spentSlot)}</dd>
          <dt>Tip slot</dt>
          <dd>{formatCount(detail.tipSlot)}</dd>
        </dl>
        {detail.tipSlot == null ? <p className="banner warn">Tip is unavailable, so stream progress is unknown.</p> : null}
        <Meter label="Created stream" fraction={created} valueText={created == null ? "Progress unknown" : formatPercent(created)} />
        <Meter label="Spent stream" fraction={spent} valueText={spent == null ? "Progress unknown" : formatPercent(spent)} />
      </section>
      <section className="stack" aria-labelledby="venue-windows">
        <h2 id="venue-windows">Windows</h2>
        {detail.windows == null ? (
          <p className="banner warn">Window list unavailable.</p>
        ) : (
          <WindowList windows={detail.windows} emptyLabel="No open windows for this venue." />
        )}
      </section>
      <section className="stack" aria-labelledby="venue-errors">
        <h2 id="venue-errors">Errors</h2>
        {detail.errors == null ? (
          <p className="banner warn">Error list unavailable.</p>
        ) : (
          <ErrorList rows={detail.errors} emptyLabel="No errors on this venue." />
        )}
      </section>
    </div>
  );
}

export function MarketRoute({ address }: { address: string }) {
  const path = marketApiPath(address);
  const detail = usePolledGet(path != null, path, parseMarketDetail, useUnauthorized());
  if (path == null) return <p role="alert">This venue address cannot be requested.</p>;
  return (
    <PollRegion snapshot={detail} loadingLabel="Loading venue…">
      {(data) => <MarketView detail={data} />}
    </PollRegion>
  );
}

"use client";

import { useState } from "react";
import { ConsoleLink } from "@/components/console-link";
import { OmittedNote, PollRegion } from "@/components/poll-region";
import { QueueCard } from "@/components/queue-card";
import { useUnauthorized } from "@/components/unauthorized";
import { Meter } from "@/components/meter";
import { progressFraction, streamFraction } from "@/lib/coverage";
import { formatCount, formatPercent, formatTime } from "@/lib/format";
import { parseIndexers, parsePolicyPage } from "@/lib/parse";
import { usePolledGet } from "@/lib/poll";
import { consoleHref, marketHref, policiesPath, policyHref } from "@/lib/routes";
import type { ChainSnapshot, IndexersSnapshot, MarketSnapshot, PolicyPage } from "@/lib/types";

function CountLink({ href, label, value }: { href: string; label: string; value: number | null }) {
  return (
    <ConsoleLink href={href}>
      {label} {formatCount(value)}
    </ConsoleLink>
  );
}

function ChainSummary({ chain }: { chain: ChainSnapshot }) {
  const tipMissing = chain.tipSlot == null || chain.lagSlots == null;
  return (
    <section className="stack" aria-labelledby="chain-summary">
      <h2 id="chain-summary">Chain</h2>
      {tipMissing ? <p className="banner warn">Tip is unavailable, so lag is unknown.</p> : null}
      <div className="split">
        <section className="panel">
          <h3>Position</h3>
          <dl className="kv">
            <dt>Block</dt>
            <dd>{formatCount(chain.height)}</dd>
            <dt>Slot</dt>
            <dd>{formatCount(chain.slot)}</dd>
            <dt>Hash</dt>
            <dd className="break-all">{chain.hash ?? "Unknown"}</dd>
            <dt>Updated</dt>
            <dd>{formatTime(chain.updatedAt)}</dd>
            <dt>Tip slot</dt>
            <dd>{formatCount(chain.tipSlot)}</dd>
            <dt>Tip lag</dt>
            <dd>{formatCount(chain.lagSlots)}</dd>
            <dt>Stability window</dt>
            <dd>{formatCount(chain.stabilitySlots)}</dd>
          </dl>
        </section>
        <section className="panel">
          <h3>History</h3>
          <dl className="kv">
            <dt>Height</dt>
            <dd>{formatCount(chain.history.height)}</dd>
            <dt>Slot</dt>
            <dd>{formatCount(chain.history.slot)}</dd>
            <dt>Covered slot</dt>
            <dd>{formatCount(chain.history.coveredSlot)}</dd>
            <dt>Hash</dt>
            <dd className="break-all">{chain.history.hash ?? "Unknown"}</dd>
          </dl>
        </section>
        <section className="panel">
          <h3>Repair</h3>
          <dl className="kv">
            <dt>State</dt>
            <dd>{chain.repair.state ?? "Unknown"}</dd>
            <dt>Height</dt>
            <dd>{formatCount(chain.repair.height)}</dd>
            <dt>Slot</dt>
            <dd>{formatCount(chain.repair.slot)}</dd>
            <dt>Target height</dt>
            <dd>{formatCount(chain.repair.targetHeight)}</dd>
            <dt>Target slot</dt>
            <dd>{formatCount(chain.repair.targetSlot)}</dd>
          </dl>
        </section>
        <section className="panel">
          <h3>Catalog</h3>
          <dl className="kv">
            <dt>Incomplete</dt>
            <dd>{formatCount(chain.catalog.incomplete)}</dd>
            <dt>Gap parked</dt>
            <dd>{formatCount(chain.catalog.gapParked)}</dd>
            <dt>Open windows</dt>
            <dd>{formatCount(chain.windows.open)}</dd>
            <dt>Pending assets</dt>
            <dd>{formatCount(chain.windows.pendingAssets)}</dd>
          </dl>
          <p>
            <CountLink href={consoleHref("/errors", { state: "retryable" })} label="Retryable errors" value={chain.errors.retryable} />
          </p>
          <p>
            <CountLink href={consoleHref("/errors", { state: "parked" })} label="Parked errors" value={chain.errors.parked} />
          </p>
        </section>
      </div>
      <section className="stack" aria-labelledby="chain-shards">
        <h3 id="chain-shards">Shards</h3>
        {chain.shards == null ? <p className="banner warn">Shard list unavailable.</p> : null}
        {chain.shards != null && chain.shards.length === 0 ? <p>No shards reported.</p> : null}
        {chain.shards?.map((shard) => {
          const policyLink = shard.currentPolicy ? policyHref(shard.currentPolicy) : null;
          return (
          <article key={shard.shard} className="panel">
            <h4>Shard {shard.shard}</h4>
            <dl className="kv">
              <dt>Current policy</dt>
              <dd className="break-all">
                {shard.currentPolicy ? (
                  policyLink ? (
                    <ConsoleLink href={policyLink}>{shard.currentPolicy}</ConsoleLink>
                  ) : (
                    shard.currentPolicy
                  )
                ) : (
                  "None"
                )}
              </dd>
              <dt>Lease until</dt>
              <dd>{formatTime(shard.leaseUntil)}</dd>
            </dl>
          </article>
          );
        })}
      </section>
      <section className="stack" aria-labelledby="chain-queues">
        <h3 id="chain-queues">Queues</h3>
        <div className="split">
          <QueueCard name="Discover" queue={chain.queues.discover} />
          <QueueCard name="Policy" queue={chain.queues.policy} />
          <QueueCard name="Asset" queue={chain.queues.asset} />
        </div>
      </section>
    </section>
  );
}

function MarketSummary({ market }: { market: MarketSnapshot }) {
  return (
    <section className="stack" aria-labelledby="market-summary">
      <h2 id="market-summary">Market</h2>
      <p>
        <CountLink href={consoleHref("/errors", { pipeline: "market", state: "retryable" })} label="Retryable errors" value={market.errors.retryable} />
        {" · "}
        <CountLink href={consoleHref("/errors", { pipeline: "market", state: "parked" })} label="Parked errors" value={market.errors.parked} />
      </p>
      <div className="split">
        <QueueCard name="Market" queue={market.queues.market} />
        <QueueCard name="Item" queue={market.queues.item} />
      </div>
      <section className="stack" aria-labelledby="market-venues">
        <h3 id="market-venues">Venues</h3>
        {market.addresses == null ? <p className="banner warn">Venue list unavailable.</p> : null}
        {market.addresses != null && market.addresses.length === 0 ? <p>No venues reported.</p> : null}
        {market.addresses?.map((venue) => {
          const href = marketHref(venue.address);
          const created = streamFraction(venue.createdSlot, venue.targetSlot);
          const spent = streamFraction(venue.spentSlot, venue.targetSlot);
          return (
            <article key={venue.address} className="panel">
              <h4 className="break-all">{href ? <ConsoleLink href={href}>{venue.address}</ConsoleLink> : venue.address}</h4>
              <dl className="kv">
                <dt>Created slot</dt>
                <dd>{formatCount(venue.createdSlot)}</dd>
                <dt>Spent slot</dt>
                <dd>{formatCount(venue.spentSlot)}</dd>
                <dt>Target slot</dt>
                <dd>{formatCount(venue.targetSlot)}</dd>
                <dt>Open windows</dt>
                <dd>{formatCount(venue.openWindows)}</dd>
                <dt>Pending</dt>
                <dd>{formatCount(venue.pending)}</dd>
              </dl>
              <Meter label="Created stream" fraction={created} valueText={created == null ? "Progress unknown" : formatPercent(created)} />
              <Meter label="Spent stream" fraction={spent} valueText={spent == null ? "Progress unknown" : formatPercent(spent)} />
            </article>
          );
        })}
      </section>
    </section>
  );
}

export function PolicyList({
  page,
  canGoBack,
  onBack,
  onNext,
}: {
  page: PolicyPage;
  canGoBack: boolean;
  onBack: () => void;
  onNext: (cursor: string) => void;
}) {
  return (
    <section className="stack" aria-labelledby="policy-list">
      <h2 id="policy-list">Policies</h2>
      <OmittedNote count={page.omitted} />
      {page.policies == null ? <p className="banner warn">Policy list unavailable.</p> : null}
      {page.policies != null && page.policies.length === 0 ? <p>No policies on this page.</p> : null}
      <div className="split">
        {page.policies?.map((item) => {
          const href = policyHref(item.policy);
          const fraction = progressFraction(item.progress, item.assetsComplete, item.pendingAssets);
          return (
            <article key={item.policy} className="panel">
              <h3 className="break-all">{href ? <ConsoleLink href={href}>{item.policy}</ConsoleLink> : item.policy}</h3>
              <dl className="kv">
                <dt>Pending assets</dt>
                <dd>{formatCount(item.pendingAssets)}</dd>
                <dt>Open windows</dt>
                <dd>{formatCount(item.openWindows)}</dd>
                <dt>Assets complete</dt>
                <dd>{formatCount(item.assetsComplete)}</dd>
                <dt>Cursor slot</dt>
                <dd>{formatCount(item.cursorSlot)}</dd>
                <dt>Gap parked</dt>
                <dd>{formatCount(item.gapParked)}</dd>
                <dt>Sync status</dt>
                <dd>{item.syncStatus ?? "Unknown"}</dd>
                <dt>Errors</dt>
                <dd>{formatCount(item.errors)}</dd>
              </dl>
              <Meter label={`${item.policy} progress`} fraction={fraction} valueText={fraction == null ? "Progress unknown" : formatPercent(fraction)} />
            </article>
          );
        })}
      </div>
      <div className="row">
        <button type="button" onClick={onBack} disabled={!canGoBack}>
          Previous policies
        </button>
        <button type="button" onClick={() => page.nextCursor && onNext(page.nextCursor)} disabled={page.nextCursor == null}>
          {page.nextCursor ? "Next policies" : "No further policies"}
        </button>
      </div>
    </section>
  );
}

export function IndexersView({ summary }: { summary: IndexersSnapshot }) {
  return (
    <div className="stack">
      <OmittedNote count={summary.omitted} />
      {summary.chain ? <ChainSummary chain={summary.chain} /> : <p className="banner warn">Chain summary unavailable.</p>}
      {summary.market ? <MarketSummary market={summary.market} /> : <p className="banner warn">Market summary unavailable.</p>}
    </div>
  );
}

function PolicyPages({
  cursor,
  canGoBack,
  onBack,
  onNext,
}: {
  cursor: string | null;
  canGoBack: boolean;
  onBack: () => void;
  onNext: (cursor: string) => void;
}) {
  const page = usePolledGet(true, policiesPath(cursor), parsePolicyPage, useUnauthorized());
  return (
    <PollRegion snapshot={page} loadingLabel="Loading policies…">
      {(data) => <PolicyList page={data} canGoBack={canGoBack} onBack={onBack} onNext={onNext} />}
    </PollRegion>
  );
}

export function IndexersRoute() {
  const summary = usePolledGet(true, "/api/indexers", parseIndexers, useUnauthorized());
  const [cursor, setCursor] = useState<string | null>(null);
  const [stack, setStack] = useState<Array<string | null>>([]);

  return (
    <div className="stack">
      <PollRegion snapshot={summary} loadingLabel="Loading indexers…">
        {(data) => <IndexersView summary={data} />}
      </PollRegion>
      <PolicyPages
        key={cursor ?? "first"}
        cursor={cursor}
        canGoBack={stack.length > 0}
        onBack={() => {
          const previous = stack[stack.length - 1] ?? null;
          if (stack.length === 0) return;
          setStack(stack.slice(0, -1));
          setCursor(previous);
        }}
        onNext={(next) => {
          setStack((current) => [...current, cursor]);
          setCursor(next);
        }}
      />
    </div>
  );
}

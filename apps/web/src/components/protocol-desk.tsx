import Link from "next/link";
import { ExternalLink } from "lucide-react";
import type { ContractRelease } from "@aggro/api";
import {
  BULK_TX_ASSET_CAP,
  BULK_TX_SERVICE_FEE,
  CHAIN_LABEL,
  MIN_TX_SERVICE_FEE,
  NFT_OUTPUT_LOVELACE,
  TX_SERVICE_FEE,
  type ChainId,
} from "@aggro/types";
import { Badge, type BadgeVariant } from "@/components/badge";
import { ChainMark } from "@/components/brand-marks";
import { CopyButton } from "@/components/copy-button";
import { PageIntro } from "@/components/page-intro";
import { PERSONAL_NAV } from "@/lib/nav";
import {
  TIP_STATUS_LABEL,
  VENUE_STATUS_LABEL,
  actionLabel,
  buildVenueRows,
  formatLovelaceAda,
  formatObservedAge,
  formatShare,
  formatSlot,
  formatSlotDistance,
  type ProtocolChain,
  type ProtocolOverview,
  type ProtocolTip,
  type TipStatus,
  type VenueRow,
  type VenueStatus,
} from "@/lib/protocol";

const TIP_VARIANT: Record<TipStatus, BadgeVariant> = { ok: "up", stale: "accent", unavailable: "default" };
const VENUE_VARIANT: Record<VenueStatus, BadgeVariant> = { active: "up", pending: "accent", disabled: "default" };
const FEE_BENEFITS = PERSONAL_NAV.find(item => item.href === "/discounts")!;

function chainName(chain: string): string {
  return CHAIN_LABEL[chain as ChainId] ?? chain;
}

const EXPLORER_HOST: Record<string, string> = { mainnet: "cexplorer.io", preprod: "preprod.cexplorer.io", preview: "preview.cexplorer.io" };
const SCRIPT_HASH = /^[0-9a-f]{56}$/;

export function explorerScriptUrl(network: string, hash: string): string | null {
  const host = EXPLORER_HOST[network];
  return host && SCRIPT_HASH.test(hash) ? `https://${host}/script/${hash}` : null;
}

function ExplorerLink({ hash, label, network }: { hash: string; label: string; network: string }) {
  const href = explorerScriptUrl(network, hash);
  if (!href) return null;
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      aria-label={`View ${label} on explorer`}
      className="nav-link inline-flex min-h-11 shrink-0 items-center gap-1 rounded-[var(--radius-control)] px-1 text-xs font-medium text-accent"
      data-testid="explorer-link"
    >
      Explorer<ExternalLink className="size-3.5" aria-hidden="true" />
    </a>
  );
}

function Stat({ label, value, testId }: { label: string; value: string; testId: string }) {
  return (
    <div className="min-w-0" data-testid={testId}>
      <dt className="text-xs text-muted">{label}</dt>
      <dd className="mt-1 break-words text-base font-semibold tabular sm:text-lg">{value}</dd>
    </div>
  );
}

function ChainTip({ tip, now, chain }: { tip: ProtocolTip; now: number; chain: string }) {
  const age = formatObservedAge(tip.observedAt, now);
  const headingId = `tip-${chain}`;
  return (
    <section aria-labelledby={headingId} className="surface-panel space-y-3 p-3 sm:p-4" data-testid="chain-tip" data-status={tip.status}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <h3 id={headingId} className="text-base font-semibold tracking-tight">Chain tip</h3>
        <Badge variant={TIP_VARIANT[tip.status]} data-testid="tip-status">{TIP_STATUS_LABEL[tip.status]}</Badge>
        {age ? <span className="text-xs text-muted" data-testid="tip-age">{age}</span> : null}
      </div>
      <dl className="grid grid-cols-2 gap-x-3 gap-y-4 lg:grid-cols-4">
        <Stat testId="tip-covered" label="Covered through" value={formatSlot(tip.coveredSlot)} />
        <Stat testId="tip-target" label="Stable target" value={formatSlot(tip.stableTargetSlot)} />
        <Stat testId="tip-observed" label={tip.status === "ok" ? "Observed live slot" : "Last observed slot"} value={formatSlot(tip.observedSlot)} />
        <Stat testId="tip-distance" label="Distance to target" value={formatSlotDistance(tip.distanceSlots)} />
      </dl>
      <details className="text-sm text-muted">
        <summary className="inline-flex min-h-11 cursor-pointer items-center rounded-[var(--radius-control)] font-medium text-foreground">
          How to read this
        </summary>
        <p className="mt-1 max-w-2xl leading-relaxed">
          The stable target is the node head minus {tip.stabilitySlots.toLocaleString("en-US")} slots. Distance is the target minus the
          covered slot, floored at zero. These are slot distances, not a completion percentage. An unknown value is shown as “—”.
        </p>
      </details>
    </section>
  );
}

const salesLabel = (count: number) => `${count.toLocaleString("en-US")} ${count === 1 ? "sale" : "sales"}`;

function VenueStats({ row }: { row: VenueRow }) {
  const liquidity = row.liquidity;
  const windows = [["24h", "1d"], ["7d", "7d"], ["30d", "30d"]] as const;
  return (
    <dl className="grid grid-cols-2 gap-x-3 gap-y-3 text-sm">
      <div className="min-w-0">
        <dt className="text-xs text-muted">Active listings</dt>
        <dd className="tabular font-medium" data-testid="venue-listings">{liquidity ? liquidity.listingCount.toLocaleString("en-US") : "—"}</dd>
      </div>
      <div className="min-w-0">
        <dt className="text-xs text-muted">Share of 30d volume</dt>
        <dd className="tabular font-medium" data-testid="venue-share">{formatShare(row.sharePermille, (row.liquidity?.sales["30d"].volumeLovelace ?? 0n) > 0n)}</dd>
      </div>
      {windows.map(([label, key]) => (
        <div key={key} className="min-w-0" data-testid={`venue-sales-${key}`}>
          <dt className="text-xs text-muted">Sales {label}</dt>
          <dd className="tabular font-medium">{liquidity ? salesLabel(liquidity.sales[key].count) : "—"}</dd>
          <dd className="tabular break-words text-xs text-muted">{liquidity ? formatLovelaceAda(liquidity.sales[key].volumeLovelace) : "—"}</dd>
        </div>
      ))}
    </dl>
  );
}

function VenueCard({ row, network }: { row: VenueRow; network: string }) {
  return (
    <li className="surface-panel flex min-w-0 flex-col gap-3 p-3 sm:p-4" data-testid="venue-card" data-venue={row.key} data-status={row.status}>
      <div className="flex min-w-0 items-center gap-3">
        <span aria-hidden="true" className="flex size-10 shrink-0 items-center justify-center rounded-[var(--radius-control)] border border-border bg-[var(--surface-inset)] text-sm font-semibold">
          {row.label.slice(0, 2)}
        </span>
        <h4 className="min-w-0 flex-1 break-words text-base font-semibold tracking-tight">{row.label}</h4>
        <Badge variant={VENUE_VARIANT[row.status]} data-testid="venue-status">{VENUE_STATUS_LABEL[row.status]}</Badge>
      </div>
      <div>
        <p className="text-xs text-muted">Supported actions</p>
        <p className="text-sm" data-testid="venue-actions">
          {row.actions.length ? row.actions.map(actionLabel).join(" · ") : "None"}
        </p>
      </div>
      <VenueStats row={row} />
      {row.profiles.length ? (
        <details className="text-sm">
          <summary className="inline-flex min-h-11 cursor-pointer items-center rounded-[var(--radius-control)] font-medium">
            Registry profiles ({row.profiles.length})
          </summary>
          <ul className="mt-1 space-y-3">
            {row.profiles.map(profile => (
              <li key={`${profile.venue}:${profile.id}`} className="min-w-0 space-y-1 border-t border-border pt-2" data-testid="venue-profile">
                <p className="break-words text-xs text-muted">
                  <span className="font-mono">{profile.id}</span> · {profile.role}
                  {profile.actions.length ? ` · ${profile.actions.map(actionLabel).join(", ")}` : ""}
                </p>
                <div className="flex min-w-0 items-center gap-2">
                  <code className="min-w-0 flex-1 break-all font-mono text-xs">{profile.paymentHash}</code>
                  <CopyButton value={profile.paymentHash} ariaLabel={`Copy payment hash of ${profile.id}`} />
                  <ExplorerLink hash={profile.paymentHash} label={`script ${profile.id}`} network={network} />
                </div>
              </li>
            ))}
          </ul>
        </details>
      ) : null}
    </li>
  );
}

function Venues({ chain }: { chain: ProtocolChain }) {
  const rows = buildVenueRows(chain.venues);
  const headingId = `venues-${chain.chain}`;
  return (
    <section aria-labelledby={headingId} className="space-y-3">
      <h3 id={headingId} className="text-base font-semibold tracking-tight">Venues</h3>
      <ul className="grid gap-3 md:grid-cols-2 xl:grid-cols-3" data-testid="venue-list">
        {rows.map(row => <VenueCard key={row.key} row={row} network={chain.network} />)}
      </ul>
    </section>
  );
}

function HashRow({ label, hash, network }: { label: string; hash: string; network?: string }) {
  return (
    <div className="min-w-0">
      <dt className="text-xs text-muted">{label}</dt>
      <dd className="mt-1 flex min-w-0 items-center gap-2">
        <code className="min-w-0 flex-1 break-all font-mono text-xs">{hash}</code>
        <CopyButton value={hash} ariaLabel={`Copy ${label}`} />
        {network ? <ExplorerLink hash={hash} label={label} network={network} /> : null}
      </dd>
    </div>
  );
}

function FeesAndContracts({ release }: { release: ContractRelease | null }) {
  return (
    <section aria-labelledby="fees-contracts" className="space-y-3">
      <h2 id="fees-contracts" className="text-lg font-semibold tracking-tight">Fees &amp; contracts</h2>
      <div className="grid gap-3 lg:grid-cols-2">
        <div className="surface-panel space-y-3 p-3 sm:p-4" data-testid="fee-schedule">
          <h3 className="text-base font-semibold tracking-tight">Aggro service fee</h3>
          <dl className="grid grid-cols-2 gap-x-3 gap-y-3 text-sm">
            <div><dt className="text-xs text-muted">Single asset</dt><dd className="tabular font-medium">{formatLovelaceAda(TX_SERVICE_FEE)}</dd></div>
            <div><dt className="text-xs text-muted">Minimum fee</dt><dd className="tabular font-medium">{formatLovelaceAda(MIN_TX_SERVICE_FEE)}</dd></div>
            <div><dt className="text-xs text-muted">Bulk, 2–{BULK_TX_ASSET_CAP} assets</dt><dd className="tabular font-medium">{formatLovelaceAda(BULK_TX_SERVICE_FEE)}</dd></div>
            <div><dt className="text-xs text-muted">Per delivered output</dt><dd className="tabular font-medium">{formatLovelaceAda(NFT_OUTPUT_LOVELACE)}</dd></div>
          </dl>
          <p className="text-sm leading-relaxed text-muted">
            Service fees are shown before holder discounts. The per-output amount is carried by each delivered asset and stays with its recipient.
          </p>
          <Link href={FEE_BENEFITS.href} className="nav-link inline-flex min-h-11 items-center gap-2 rounded-[var(--radius-control)] text-sm font-medium text-accent">
            <FEE_BENEFITS.icon className="size-4" aria-hidden="true" />
            {FEE_BENEFITS.label}
          </Link>
        </div>
        <div className="surface-panel space-y-3 p-3 sm:p-4" data-testid="contract-release">
          <h3 className="text-base font-semibold tracking-tight">Contract release</h3>
          {release ? (
            <dl className="space-y-3 text-sm">
              <div className="grid grid-cols-2 gap-3">
                <div className="min-w-0"><dt className="text-xs text-muted">Release</dt><dd className="break-all font-mono text-xs" data-testid="release-id">{release.id}</dd></div>
                <div className="min-w-0"><dt className="text-xs text-muted">Network</dt><dd className="font-medium capitalize">{release.network}</dd></div>
              </div>
              <HashRow label="Ask script hash" hash={release.scripts.ask.hash} network={release.network} />
              <HashRow label="Bid script hash" hash={release.scripts.bid.hash} network={release.network} />
              <HashRow label="Registry script hash" hash={release.scripts.registry.hash} network={release.network} />
              <HashRow label="Blueprint SHA-256" hash={release.blueprintSha256} />
            </dl>
          ) : (
            <p className="text-sm text-muted" data-testid="release-missing">Contract release not yet published.</p>
          )}
        </div>
      </div>
    </section>
  );
}

function MidnightSoon() {
  return (
    <section aria-labelledby="midnight-soon" className="surface-panel space-y-2 p-3 sm:p-4" data-testid="midnight-soon">
      <div className="flex flex-wrap items-center gap-3">
        <ChainMark chain="midnight" className="size-5" />
        <h2 id="midnight-soon" className="text-lg font-semibold tracking-tight">{CHAIN_LABEL.midnight}</h2>
        <Badge size="s">Coming soon</Badge>
      </div>
      <p className="max-w-xl text-sm leading-relaxed text-muted">
        Midnight has no live venues, indexing or trading in Aggro yet. Its protocol facts will appear here when it launches.
      </p>
    </section>
  );
}

export function ProtocolDesk({ overview, release, now }: { overview: ProtocolOverview; release: ContractRelease | null; now: number }) {
  return (
    <div className="space-y-6" data-testid="protocol-desk">
      <PageIntro title="Protocol" />
      {overview.chains.map(chain => (
        <section key={chain.chain} aria-labelledby={`chain-${chain.chain}`} className="space-y-3" data-testid="protocol-chain" data-chain={chain.chain}>
          <div className="flex flex-wrap items-center gap-3">
            <ChainMark chain={chain.chain} className="size-5" />
            <h2 id={`chain-${chain.chain}`} className="text-lg font-semibold tracking-tight">{chainName(chain.chain)}</h2>
            <span className="text-xs capitalize text-muted">{chain.network}</span>
          </div>
          <ChainTip tip={chain.tip} now={now} chain={chain.chain} />
          <Venues chain={chain} />
        </section>
      ))}
      <FeesAndContracts release={release} />
      <MidnightSoon />
    </div>
  );
}

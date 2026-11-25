import type { ReactNode } from "react";
import { catalogNftCount, type CollectionRecord } from "@aggro/types";
import { compactNumber, formatAda } from "@aggro/tx";
import { UsdHint } from "@/components/ada-usd";
import { LockGlyph, UnlockGlyph } from "@/components/brand-marks";
import { CollectionSyncStatus } from "@/components/collection-sync-status";
import { OwnerOnly } from "@/components/owner-only";
import { collectionOwnerKey } from "@/lib/owner";

function policyExpiry(value?: string): Date | undefined {
  if (
    !value ||
    !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,3})?Z$/.test(value)
  ) {
    return undefined;
  }
  const date = new Date(value);
  return Number.isFinite(date.getTime()) &&
    date.toISOString().slice(0, 19) === value.slice(0, 19)
    ? date
    : undefined;
}

function PolicyLockStatus({ collection }: { collection: CollectionRecord }) {
  const locked = collection.policyLocked;
  const expiresAt = policyExpiry(collection.policyExpiresAt);
  if (locked == null || (collection.policyExpiresAt != null && !expiresAt)) {
    return <span className="text-muted">Unknown</span>;
  }
  // The API evaluates expiry against its clock. Use that persisted result so
  // server rendering and hydration cannot disagree at the expiry boundary.
  const scheduled = !locked && expiresAt != null;
  const Icon = locked ? LockGlyph : UnlockGlyph;
  const label = locked ? "Locked" : scheduled ? "Locks" : "Open";
  const timestamp = expiresAt?.toISOString();
  const explanation = locked
    ? "Minting is permanently closed by the native policy."
    : "Not permanently expired; signing keys may no longer be available.";
  return (
    <span
      data-testid="policy-lock"
      data-locked={locked ? "true" : "false"}
      title={explanation}
      className={`inline-flex min-w-0 max-w-full flex-col ${scheduled ? "whitespace-normal" : "overflow-hidden whitespace-nowrap"} ${locked ? "text-up" : "text-down"}`}
    >
      <span className="inline-flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5">
        <Icon className="h-3.5 w-3.5 shrink-0" />
        <span>{label}</span>{" "}
        {scheduled && timestamp ? (
          <time dateTime={timestamp} aria-label={timestamp} className="text-sm">
            {timestamp.slice(0, 10)}
          </time>
        ) : null}
      </span>
      {scheduled && timestamp ? (
        <span className="text-[11px] text-muted">
          {timestamp.slice(11, 19)} UTC
        </span>
      ) : null}
      <span className="sr-only">{explanation}</span>
    </span>
  );
}

function QuoteLine({
  title,
  className,
  children,
  allowWrap = false,
}: {
  title: string;
  className: string;
  children: ReactNode;
  allowWrap?: boolean;
}) {
  return (
    <p
      className={`${className} min-w-0 ${allowWrap ? "whitespace-normal break-words" : "overflow-hidden whitespace-nowrap"}`}
      title={title}
    >
      {children}
    </p>
  );
}

function positiveLovelace(value?: string): boolean {
  if (!value) return false;
  try {
    return BigInt(value) > 0n;
  } catch {
    return false;
  }
}

function royaltyLabel(bps?: number): string {
  return `${(bps ?? 0) / 100}%`;
}

export function CollectionQuotes({
  collection,
  size = "card",
  showFloor = true,
  showAssets = false,
  showRoyalty = true,
  volumeLovelace,
}: {
  collection: CollectionRecord;
  size?: "header" | "card" | "market";
  showFloor?: boolean;
  showAssets?: boolean;
  showRoyalty?: boolean;
  /** Overrides `collection.volumeLovelace` (e.g. a 24h / 7d / 30d window). */
  volumeLovelace?: string;
}) {
  const volume = volumeLovelace ?? collection.volumeLovelace;
  const volumeLive = positiveLovelace(volume);
  const header = size === "header";
  const market = size === "market";
  const cip68 = collection.metadataStandard === "cip-68";
  const nfts = catalogNftCount(collection);
  const onChain = collection.onChainAssetCount ?? (cip68 ? nfts * 2 : nfts);
  const quoteCount =
    (showAssets && !header ? 1 : 0) +
    (showFloor ? 1 : 0) +
    1 +
    (showRoyalty ? 1 : 0);
  const cols =
    quoteCount === 3
      ? "grid-cols-3"
      : quoteCount === 2
        ? "grid-cols-2"
        : "grid-cols-1";
  const box = header
    ? "flex min-w-0 flex-col gap-2 overflow-hidden"
    : market
      ? "flex min-w-0 flex-col justify-center"
      : "flex min-w-0 flex-col overflow-hidden px-1.5 py-1.5";
  const label = header
    ? "shrink-0 truncate text-[11px] font-semibold uppercase tracking-[0.12em] text-muted"
    : market
      ? "market-quote-label"
      : "text-[10px] font-semibold uppercase leading-none text-muted";
  const value = header
    ? "min-w-0 text-left text-base font-medium tabular"
    : "mt-0.5 text-xs font-medium tabular";
  const valueRow = header
    ? "flex min-w-0 flex-wrap items-baseline gap-x-1 gap-y-1 text-base font-medium tabular"
    : market
      ? "market-quote-value flex items-baseline gap-x-1 tabular"
      : "mt-0.5 flex items-baseline gap-x-1 text-xs font-medium tabular";
  const floor =
    positiveLovelace(collection.floorLovelace) && collection.floorLovelace
      ? formatAda(collection.floorLovelace, collection.chain)
      : "-";
  const volumeText = formatAda(
    volumeLive && volume ? volume : "0",
    collection.chain,
  );
  const royalty = royaltyLabel(collection.royaltyBps);
  const assetsHint = cip68 ? `CIP-68 • ${compactNumber(onChain)} on-chain` : "";
  const assetsText = assetsHint
    ? `${compactNumber(nfts)} • ${assetsHint}`
    : compactNumber(nfts);
  const floorQuote = showFloor ? (
    <div className={market ? "market-quote" : box} data-quote="floor">
      <p className={label}>Floor</p>
      <QuoteLine allowWrap title={floor} className={valueRow}>
        <span className="min-w-0 max-w-full shrink-0 truncate">{floor}</span>
        {header && positiveLovelace(collection.floorLovelace) ? (
          <UsdHint lovelace={collection.floorLovelace} size="sm" />
        ) : null}
      </QuoteLine>
    </div>
  ) : null;
  const volumeQuote = (
    <div className={market ? "market-quote" : box} data-quote="volume">
      <p className={label}>Volume</p>
      <QuoteLine allowWrap title={volumeText} className={valueRow}>
        <span className="min-w-0 max-w-full shrink-0 truncate">{volumeText}</span>
        {header && volumeLive && volume ? (
          <UsdHint lovelace={volume} size="sm" />
        ) : null}
      </QuoteLine>
    </div>
  );

  return (
    <div
      className={
        header
          ? "collection-header-quotes grid w-full min-w-0 grid-cols-2 items-start gap-x-3 gap-y-3 sm:grid-cols-3 lg:grid-cols-6"
          : market
            ? `market-quotes grid w-full min-w-0 ${cols} items-center gap-0`
            : `collection-card-quotes grid w-full min-w-0 ${cols} gap-1.5`
      }
      data-testid="collection-quotes"
    >
      {showAssets && !header ? (
        <div className={box} data-quote="assets">
          <p className={label}>Assets</p>
          <QuoteLine title={assetsText} className={value}>
            {compactNumber(nfts)}
          </QuoteLine>
        </div>
      ) : null}
      {market ? (
        <>
          {volumeQuote}
          {floorQuote}
        </>
      ) : (
        <>
          {floorQuote}
          {volumeQuote}
        </>
      )}
      {showRoyalty ? (
        <div className={box} data-quote="royalty">
          <p className={label}>Royalty</p>
          <QuoteLine title={royalty} className={value}>
            {royalty}
          </QuoteLine>
        </div>
      ) : null}
      {header ? (
        <>
          <div className={box} data-quote="assets">
            <p className={label}>Assets</p>
            <QuoteLine title={assetsText} className={valueRow}>
              <span className="shrink-0">{compactNumber(nfts)}</span>
              {assetsHint ? (
                <span className="min-w-0 truncate text-[11px] font-medium text-muted">
                  {assetsHint}
                </span>
              ) : null}
            </QuoteLine>
          </div>
          <div className={box} data-quote="policy">
            <p className={label}>Policy</p>
            <QuoteLine allowWrap title="Minting policy status" className={value}>
              <PolicyLockStatus collection={collection} />
            </QuoteLine>
          </div>
          {/* The indexer's catalog marker and the owner-signed re-sync mean nothing to a guest. */}
          <OwnerOnly ownerStakeKey={collectionOwnerKey(collection)}>
            <div className={box} data-quote="sync">
              <p className={label}>Sync</p>
              <QuoteLine title="Collection sync status" className={value}>
                <CollectionSyncStatus
                  policyId={collection.policyId}
                  chain={collection.chain ?? "cardano"}
                  assetsComplete={collection.assetsComplete}
                  syncStatus={collection.syncStatus}
                  lastSyncedAt={collection.lastSyncedAt}
                />
              </QuoteLine>
            </div>
          </OwnerOnly>
        </>
      ) : null}
    </div>
  );
}

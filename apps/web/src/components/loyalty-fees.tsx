"use client";
import { Badge } from "@/components/badge";
import { Button } from "@/components/ui/button";
import { useCallback, useEffect, useRef, useState } from "react";
import { publicAPI } from "@/lib/public-api";
import { useWalletSession } from "./wallet-session";
import { loyaltyKey, loyaltyToken, loyaltyWallet, verifyLoyalty, forgetLoyaltyProof } from "@/lib/loyalty";
import { HolderBenefits } from "./holder-benefits";
import { aggroServiceFee } from "@aggro/tx";
import { BENEFITS_CHANGED, ensureFreshHolderDiscovery, refreshWalletBenefits, skipHolderBenefits } from "@/lib/holder-benefits";
import { connectedNetworkError } from "@/lib/listing-access";
import { guestFeeTiers } from "@/lib/guest-fee-tiers";

type Summary = Awaited<ReturnType<typeof publicAPI.loyaltySummary>>;
export function LoyaltyFees() {
  const session = useWalletSession();
  const key = loyaltyKey(session);
  const discoverHolderHints = session.discoverHolderHints;
  const [result, setResult] = useState<{ key: string; data?: Summary; error?: string; refreshing?: boolean }>({ key: "" });
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(() => {
    // Retain the child that owns an open purchase review, while withholding
    // stale prices and eligibility until the new summary arrives.
    setResult(current => ({ ...current, error: undefined, refreshing: true }));
    setRevision(value => value + 1);
  }, []);
  useEffect(() => { window.addEventListener(BENEFITS_CHANGED, refresh); return () => window.removeEventListener(BENEFITS_CHANGED, refresh); }, [refresh]);
  const [verifyingKey, setVerifying] = useState<string | null>(null);
  const verifying = verifyingKey === key;
  const currentKey = useRef<string | null>(key);
  const verificationAbort = useRef<AbortController | null>(null);
  useEffect(() => {
    currentKey.current = key;
    return () => { currentKey.current = null; verificationAbort.current?.abort(); };
  }, [key]);
  const identity = JSON.stringify({address:session.address,stakeAddress:session.stakeAddress,networkId:session.networkId,addresses:session.address ? [session.address] : []});
  const connected = session.isConnected;
  const networkError = connectedNetworkError(session);
  useEffect(() => {
    if (!connected || networkError) return;
    const snapshot = { ...JSON.parse(identity), discoverHolderHints } as typeof session;
    let cancelled = false;
    const controller = new AbortController();
    Promise.resolve().then(async () => { await ensureFreshHolderDiscovery(snapshot, controller.signal); return publicAPI.loyaltySummary({ body: { wallet: loyaltyWallet(snapshot), sessionToken: loyaltyToken(snapshot) }, signal: controller.signal }); })
      .then(data => { if (!cancelled) setResult({ key, data }); })
      .catch(error => { if (!cancelled) setResult(current => ({ key, data: current.key === key ? current.data : undefined, error: error instanceof Error ? error.message : "Fee history is unavailable." })); });
    return () => { cancelled = true; controller.abort(); };
  }, [key, revision, networkError, identity, connected, discoverHolderHints]);
  const retainedSummary = result.key === key ? result.data : undefined;
  const summary = !result.refreshing && !result.error ? retainedSummary : undefined;
  const error = result.key === key ? result.error : undefined;
  async function verify() {
    verificationAbort.current?.abort();
    const controller = new AbortController();
    verificationAbort.current = controller;
    setVerifying(key);
    try { await verifyLoyalty(session,()=>currentKey.current===key,controller.signal); if(currentKey.current===key)setRevision(value => value + 1); }
    catch (cause) { if(currentKey.current===key)setResult({ key, error: cause instanceof Error ? cause.message : "Identity verification failed." }); }
    finally { setVerifying(current=>current===key?null:current); }
  }
  function chooseBaseFees() {
    forgetLoyaltyProof(session);
    skipHolderBenefits(session);
  }
  const validSchedule = summary?.tiers?.length === 4 && summary.tiers.every((tier, index) => tier.minimumConfirmedCount === index * 100 && /^[0-9]+$/.test(tier.singleLovelace) && /^[0-9]+$/.test(tier.batchLovelace));
  const categoryCount = summary?.holderCategories?.length ?? 0;
  const eligible = Boolean(session.stakeAddress) && summary?.health === "healthy" && summary.identityVerified && summary.holderEligibility === "eligible" && categoryCount > 0 && categoryCount <= 2 && new Set(summary.holderCategories).size === categoryCount;
  const consistentSchedule = validSchedule && summary!.tiers!.every(row => row.singleLovelace === aggroServiceFee(1, row.minimumConfirmedCount, eligible ? categoryCount : 0).toString() && row.batchLovelace === aggroServiceFee(2, row.minimumConfirmedCount, eligible ? categoryCount : 0).toString());
  const healthy = summary?.health === "healthy" && consistentSchedule;
  const current = !networkError && !error && healthy ? summary : undefined;
  const tierProgress = current ? Math.min(100, current.confirmedCount % 100) : 0;
  const reduction = current ? Math.round((1 - Number(current.currentFeeLovelace) / 5_000_000) * 100) : 0;

  return (
    <section id="aggro-fees" aria-labelledby="aggro-fees-title" className="glass overflow-hidden">
      <div className="space-y-4 p-3 sm:p-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 id="aggro-fees-title" className="text-lg font-semibold">Your Aggro fees</h2>
            <p className="mt-1 max-w-lg text-sm text-muted">Every 100 qualifying transactions unlocks lower fees.</p>
          </div>
          {current ? <Badge size="s" variant="accent">{reduction > 0 ? `${reduction}% lower fees` : "Base rate"}</Badge> : null}
        </div>

        {!session.isConnected ? (
          <Button variant="primary" type="button" className="max-w-full whitespace-normal px-4 py-2 text-sm" onClick={() => session.openConnect({ chain: "cardano" })}>Connect to see your fees</Button>
        ) : networkError ? (
          <p role="alert" className="text-sm text-danger">{networkError}</p>
        ) : error ? (
          <div className="space-y-3 text-sm">
            <p role="alert" className="text-danger">{error}</p>
            <div className="flex flex-wrap gap-2">
              <Button type="button" className="max-w-full whitespace-normal px-3 py-2" onClick={() => refreshWalletBenefits(session)}>Retry fee history</Button>
              {session.canSignData ? <Button variant="primary" type="button" disabled={verifying} className="max-w-full whitespace-normal px-3 py-2" onClick={() => void verify()}>{verifying ? "Verifying…" : "Verify wallet again"}</Button> : null}
            </div>
            <p className="text-muted">Your earned progress is preserved. You can explicitly use base fees for this session until you verify again.</p>
            <Button type="button" className="max-w-full whitespace-normal px-3 py-2" onClick={chooseBaseFees}>Use base fees (5 / 25 ADA)</Button>
            <Button type="button" className="max-w-full whitespace-normal px-3 py-2" onClick={() => skipHolderBenefits(session)}>Continue at loyalty fee without holder benefit</Button>
          </div>
        ) : !summary ? (
          <div role="status" data-testid="fee-summary-loading" className="min-h-[24rem] space-y-3 text-sm text-muted sm:min-h-[14rem]">
            <p>Loading your fee history…</p>
            <div aria-hidden="true" className="space-y-3">
              <div className="media-skeleton h-12 rounded-xl" />
              <div className="media-skeleton h-28 rounded-xl" />
            </div>
          </div>
        ) : (
          <div className="space-y-4">
            {current ? (
              <div className="space-y-3">
                <div className="flex items-end justify-between gap-3">
                  <div>
                    <p className="text-xs font-medium text-muted">{current.confirmedCount >= 300 ? "All discounts earned" : "Next discount"}</p>
                    <h3 className="mt-1 text-xl font-semibold tracking-tight sm:text-2xl">
                      {current.confirmedCount >= 300 ? "Lowest fees unlocked" : `${current.remainingToNextTier} more ${current.remainingToNextTier === 1 ? "transaction" : "transactions"}`}
                    </h3>
                  </div>
                  {current.confirmedCount < 300 ? <span aria-hidden="true" className="shrink-0 text-sm tabular-nums text-muted"><strong className="text-foreground">{tierProgress}</strong> / 100</span> : null}
                </div>
                {current.confirmedCount < 300 ? (
                  <div role="progressbar" aria-label="Progress to next fee tier" aria-valuemin={0} aria-valuemax={100} aria-valuenow={tierProgress} aria-valuetext={`${tierProgress} of 100 confirmed transactions in this tier`} className="h-3 overflow-hidden rounded-full bg-accent/10 ring-1 ring-inset ring-accent/15">
                    <div className="h-full rounded-full bg-accent" style={{ width: `${tierProgress}%` }} />
                  </div>
                ) : null}
                <p className="text-sm text-muted"><strong className="font-medium text-foreground">{current.confirmedCount}</strong> confirmed transactions <span aria-hidden="true" className="px-1">·</span> <span className="whitespace-nowrap">{current.pendingCount} pending</span></p>
              </div>
            ) : (
              <p role="status" className="text-sm text-muted">Fee history is delayed or temporarily unavailable. Your earned progress is preserved.</p>
            )}
            {!summary.identityVerified ? (
              <div className="space-y-2 text-sm">
                <p className="text-muted">Verify wallet ownership to use your confirmed history.</p>
                {session.canSignData ? <Button variant="primary" type="button" disabled={verifying} onClick={() => void verify()} className="max-w-full whitespace-normal px-4 py-2">{verifying ? "Verifying…" : "Verify wallet for discounts"}</Button> : <p className="text-muted">This wallet does not support identity proofs. Trading remains available at base fees.</p>}
              </div>
            ) : null}
          </div>
        )}
      </div>

      {retainedSummary && !networkError ? <HolderBenefits summary={retainedSummary} refreshing={!summary} onRefresh={refresh} isCurrent={() => currentKey.current === key} /> : null}
      <table className="w-full table-fixed text-left text-sm">
        <caption className="sr-only">Aggro service fee tiers</caption>
        <thead className="border-y border-border bg-background/25 text-xs text-muted">
          <tr>
            <th scope="col" className="w-[44%] px-3 py-3 font-medium sm:px-4">Confirmed TXs</th>
            <th scope="col" className="px-2 py-3 font-medium">1 asset</th>
            <th scope="col" className="px-2 py-3 pr-3 font-medium sm:pr-4">2–10 assets</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-border">
          {session.isConnected && !summary && !networkError && !error ? Array.from({ length: 4 }, (_, index) => <tr key={`loading-${index}`} aria-hidden="true">
            <td colSpan={3} className="h-12 px-3 py-3 sm:px-4"><div className="media-skeleton h-5 rounded-md" /></td>
          </tr>) : null}
          {(consistentSchedule ? summary?.tiers ?? [] : []).map(({ minimumConfirmedCount: threshold, singleLovelace, batchLovelace }) => {
            const originalSingle = aggroServiceFee(1, threshold);
            const originalBatch = aggroServiceFee(2, threshold);
            const active = current && current.confirmedCount >= threshold && (threshold === 300 || current.confirmedCount < threshold + 100);
            return (
              <tr key={threshold} aria-current={active ? "true" : undefined} className={active ? "bg-accent/10" : undefined}>
                <th scope="row" className="px-3 py-3 font-medium sm:px-4">
                  <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span>{threshold === 300 ? "300+" : `${threshold}–${threshold + 99}`}</span>
                    {active ? <Badge size="s" variant="accent">Your rate</Badge> : null}
                  </span>
                </th>
                <td className={`px-2 py-3 tabular-nums ${active ? "font-semibold" : "text-muted"}`}><TierPrice original={originalSingle} final={BigInt(singleLovelace)} discounted={Boolean(healthy && eligible)} /></td>
                <td className={`px-2 py-3 pr-3 tabular-nums sm:pr-4 ${active ? "font-semibold" : "text-muted"}`}><TierPrice original={originalBatch} final={BigInt(batchLovelace)} discounted={Boolean(healthy && eligible)} /></td>
              </tr>
            );
          })}
        </tbody>
      </table>
      <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border p-3 sm:p-4">
        <p className="max-w-md text-xs leading-relaxed text-muted">Each batch counts once. Pending transactions count after stable confirmation. Discounts apply to future transactions.</p>
        {session.isConnected && !networkError && summary && !error ? <Button type="button" className="max-w-full whitespace-normal shrink-0 px-3 py-2 text-xs" onClick={() => refreshWalletBenefits(session)}>Refresh fee history</Button> : null}
        {summary?.identityVerified && !networkError && !error ? <span className="sr-only">Wallet ownership verified</span> : null}
      </div>
    </section>
  );
}

function TierPrice({ original, final, discounted }: { original: bigint; final: bigint; discounted: boolean }) {
  const ada = (value: bigint) => String(Number(value) / 1_000_000);
  const deduction = original - final;
  if (!discounted || deduction <= 0n) return <>{ada(original)} <span className="text-xs font-normal">ADA</span></>;
  return <span className="inline-flex max-w-full flex-col items-start gap-1" aria-label={`Original ${ada(original)} ADA, holder discount ${ada(deduction)} ADA, final ${ada(final)} ADA`}>
    <span aria-hidden="true" className="flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5 text-[11px] font-normal leading-tight"><s className="text-muted">{ada(original)} ADA</s><span className="whitespace-nowrap font-medium text-emerald-700 dark:text-emerald-400">−{ada(deduction)} ADA</span></span>
    <span aria-hidden="true" className="whitespace-nowrap font-semibold text-foreground">{ada(final)} <span className="text-xs font-normal">ADA</span></span>
  </span>;
}

/** Loyalty ladder before holder discounts, for visitors without a wallet. A guest pays the first row. */
export function GuestFeeTiers() {
  const session = useWalletSession();
  const tiers = guestFeeTiers();
  return (
    <section id="aggro-fees" aria-labelledby="aggro-fees-title" className="glass overflow-hidden" data-testid="guest-fee-tiers">
      <div className="space-y-4 p-3 sm:p-4">
        <div>
          <h2 id="aggro-fees-title" className="text-lg font-semibold">Aggro fees</h2>
          <p className="mt-1 max-w-lg text-sm text-muted">Every 100 qualifying transactions unlocks lower fees. These are loyalty rates before holder discounts. Without a verified wallet you pay the {tiers[0]!.minimumConfirmedCount}–{tiers[1]!.minimumConfirmedCount - 1} rate. Connect and verify your wallet to use your history.</p>
        </div>
        <Button variant="primary" type="button" className="max-w-full whitespace-normal px-4 py-2 text-sm" onClick={() => session.openConnect({ chain: "cardano" })}>Connect to see your fees</Button>
      </div>
      <table className="w-full table-fixed text-left text-sm">
        <caption className="sr-only">Aggro service fee tiers</caption>
        <thead className="border-y border-border bg-background/25 text-xs text-muted">
          <tr>
            <th scope="col" className="w-[44%] px-3 py-3 font-medium sm:px-4">Confirmed TXs</th>
            <th scope="col" className="px-2 py-3 font-medium">1 asset</th>
            <th scope="col" className="px-2 py-3 pr-3 font-medium sm:pr-4">2–10 assets</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-border">
          {tiers.map((row, index) => (
            <tr key={row.tier}>
              <th scope="row" className="px-3 py-3 font-medium sm:px-4">{index === tiers.length - 1 ? `${row.minimumConfirmedCount}+` : `${row.minimumConfirmedCount}–${tiers[index + 1]!.minimumConfirmedCount - 1}`}</th>
              <td className="px-2 py-3 tabular-nums text-muted"><TierPrice original={row.singleLovelace} final={row.singleLovelace} discounted={false} /></td>
              <td className="px-2 py-3 pr-3 tabular-nums text-muted sm:pr-4"><TierPrice original={row.batchLovelace} final={row.batchLovelace} discounted={false} /></td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="border-t border-border p-3 text-xs leading-relaxed text-muted sm:p-4">Each batch counts once. Pending transactions count after stable confirmation. Discounts apply to future transactions.</p>
    </section>
  );
}

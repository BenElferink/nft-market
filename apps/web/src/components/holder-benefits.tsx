"use client";
import { Badge } from "@/components/badge";
import { Button } from "@/components/ui/button";
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { Check, ShieldCheck, RefreshCw, ArrowRight, ShoppingBag } from "lucide-react";
import { buyIntent, collectionRoyalty } from "@aggro/tx";
import { collectionPath, type TxIntent } from "@aggro/types";
import { publicAPI } from "@/lib/public-api";
import { loyaltyKey, loyaltyToken, loyaltyWallet, verifyLoyalty } from "@/lib/loyalty";
import { BAD_FOX_POLICY, discardHolderHints, discoveredHolderHints, holderAcquisitionPending, ensureFreshHolderDiscovery, skipHolderBenefits } from "@/lib/holder-benefits";
import { listingAccess } from "@/lib/listing-access";
import { useWalletSession } from "./wallet-session";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { MediaImage } from "./media-image";
import { collectionArt } from "@/lib/collection-art";

type Summary = Awaited<ReturnType<typeof publicAPI.loyaltySummary>>;
type Props = { summary: Summary; refreshing?: boolean; onRefresh: () => void; isCurrent: () => boolean };
export function HolderBenefits(props: Props) {
  const session = useWalletSession();
  return <WalletHolderBenefits key={loyaltyKey(session)} {...props} />;
}
function WalletHolderBenefits({ summary, refreshing = false, onRefresh, isCurrent }: Props) {
  const session = useWalletSession();
  const buyButton = useRef<HTMLButtonElement>(null);
  const section = useRef<HTMLDivElement>(null);
  const [failedLogo, setFailedLogo] = useState<string>();
  const attempt = useRef(false);
  const verificationAbort = useRef<AbortController | null>(null);
  useEffect(() => () => verificationAbort.current?.abort(), []);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [acquisitionPending, setAcquisitionPending] = useState(false);
  const [pending, setPending] = useState<TxIntent | null>(null);
  const waitingForAcquisition = acquisitionPending || holderAcquisitionPending(session, BAD_FOX_POLICY);
  const category = summary.benefitCategories?.find(row => row.policyId === BAD_FOX_POLICY);
  if (!category) return null;
  // A stake address is only a prerequisite; the server still proves identity and ownership.
  const hasStakeAddress = Boolean(session.stakeAddress);
  const applied = !refreshing && hasStakeAddress && summary.identityVerified && summary.health === "healthy" && category.eligibility === "eligible";
  const unavailable = refreshing || summary.health !== "healthy" || category.eligibility === "unavailable";
  const listing = category.listing;
  const access = listing ? listingAccess({ listing, connectedAddress: session.address, connectedStake: session.stakeAddress, connectedAddresses: session.addresses, connectedChain: session.connectedChain }) : null;
  async function verify() {
    if (attempt.current || !hasStakeAddress || !isCurrent()) return;
    attempt.current = true;
    const controller = new AbortController();
    verificationAbort.current = controller;
    setBusy(true); setError(undefined); setPending(null);
    const current = () => !controller.signal.aborted && isCurrent();
    try {
      if (!session.canSignData || !session.signLoyaltyData) throw new Error("This wallet cannot sign holder proofs. You can continue without the holder benefit at your loyalty fee.");
      if (!session.discoverHolderHints) throw new Error("Couldn't verify holdings. Reconnect your wallet and retry, or continue without the holder benefit.");
      discardHolderHints(session);
      await ensureFreshHolderDiscovery(session, controller.signal);
      if (!current()) { discardHolderHints(session); return; }
      const hints = discoveredHolderHints(session);
      let token: string | undefined;
      try { token = loyaltyToken(session); } catch { /* Explicit verification renews an expired proof. */ }
      if (!token) await verifyLoyalty(session, current, controller.signal);
      // Each NFT payment credential is linked explicitly; no account histories are merged.
      const fresh = await publicAPI.loyaltySummary({ signal: controller.signal, body: { wallet: loyaltyWallet(session), sessionToken: loyaltyToken(session) } });
      if (!current()) return;
      const controlled = new Set(fresh.holderEligibility === "eligible" ? [session.address, ...(fresh.holderEvidence ?? []).map(row => row.holderAddress)] : []);
      for (const address of new Set([session.address, ...hints.map(row => row.address)].filter((value): value is string => Boolean(value)))) {
        if (controlled.has(address)) continue;
        const challenge = await publicAPI.loyaltyPaymentChallenge({ signal: controller.signal, body: { wallet: loyaltyWallet(session), sessionToken: loyaltyToken(session)!, address } });
        if (!current()) return;
        const signed = await session.signLoyaltyData(challenge.address, challenge.message, loyaltyKey(session));
        if (!current()) return;
        await publicAPI.loyaltyPaymentVerify({ signal: controller.signal, body: { challengeId: challenge.challengeId, ...signed } });
        if (!current()) return;
      }
      if (current()) onRefresh();
    } catch (cause) { if (current()) setError(cause instanceof Error ? cause.message : "Couldn't verify holdings. Retry or continue without the holder benefit."); }
    finally { attempt.current = false; if (current()) setBusy(false); }
  }
  const logo = category.collection ? collectionArt(category.collection).logo : "";
  return <div ref={section} tabIndex={-1} className="space-y-3 border-t border-border bg-background/15 p-3 sm:p-4" data-testid="holder-benefits">
    <div className="flex items-start gap-3">
      <div className="flex h-12 w-12 shrink-0 items-center justify-center overflow-hidden rounded-xl border border-border bg-background text-xs text-muted" role="img" aria-label="Bad Fox 3D collection">
        {logo && logo !== failedLogo ? <MediaImage src={logo} alt="Bad Fox 3D" onError={() => setFailedLogo(logo)} className="h-full w-full object-cover" /> : <span aria-hidden="true">BF3D</span>}
      </div>
      <div className="min-w-0 flex-1"><div className="flex flex-wrap items-center gap-2"><h3 className="font-medium">Bad Fox 3D holder benefit</h3><Badge size="s" variant={error ? "down" : applied ? "up" : "accent"} icon={applied && !error ? <Check className="size-3.5" /> : undefined}>{error ? "Verification failed" : busy ? "Verifying…" : waitingForAcquisition && !applied ? "Pending first acquisition" : applied ? "Applied" : unavailable ? "Unavailable" : !hasStakeAddress ? "Stake identity required" : category.eligibility === "not-held" ? "Not held" : category.eligibility === "opted-out" ? "Not applied" : "Verify holdings"}</Badge></div>
        <p className="mt-1 text-sm text-muted">Save 1 ADA per single or 5 ADA per batch.</p>
      </div>
    </div>
    {unavailable ? <p role="status" className="text-sm text-muted">Holder verification or fee accounting is temporarily unavailable.</p> : null}
    {!hasStakeAddress ? <p role="status" className="text-sm text-muted">Holder savings require a verified stake identity. Your payment-identity loyalty fees and progress still apply.</p> : null}
    {error ? <p role="alert" className="break-words text-sm text-danger">Couldn&apos;t verify holdings. {error}</p> : null}
    <div className="flex flex-wrap items-center gap-2 text-sm">
      {!unavailable && hasStakeAddress ? <Button type="button" variant={applied ? "secondary" : "primary"} className={`max-w-full whitespace-normal inline-flex items-center gap-1.5 px-3 py-2 font-medium ${applied ? "bg-up/10 text-emerald-700 dark:text-emerald-400 hover:bg-up/20" : ""}`} disabled={busy} onClick={() => void verify()}>{busy || applied ? <RefreshCw className={`h-3.5 w-3.5 ${busy ? "animate-spin motion-reduce:animate-none" : ""}`} aria-hidden="true" /> : <ShieldCheck className="h-3.5 w-3.5" aria-hidden="true" />}{busy ? "Verifying…" : error ? "Retry holder verification" : applied ? "Refresh holder verification" : "Verify holder benefit"}</Button> : null}
      {error ? <Button type="button" className="max-w-full whitespace-normal px-3 py-2" onClick={() => { skipHolderBenefits(session); setError(undefined); onRefresh(); }}>Continue at loyalty fee without holder benefit</Button> : null}
      <Link className="btn-ghost inline-flex items-center gap-1 px-3 py-2" href={collectionPath(BAD_FOX_POLICY, "cardano")}>View collection<ArrowRight className="h-3.5 w-3.5" aria-hidden="true" /></Link>
      <Button ref={buyButton} type="button" className="max-w-full whitespace-normal inline-flex items-center gap-1.5 px-3 py-2" disabled={busy || waitingForAcquisition || unavailable || !listing || !access?.canBuy || listing.venue !== "aggro"} onClick={() => { if (listing && access?.canBuy && listing.venue === "aggro") setPending(buyIntent([listing], collectionRoyalty(listing, category.collection ? [category.collection] : []))); }}><ShoppingBag className="h-3.5 w-3.5" aria-hidden="true" />Buy lowest on Aggro</Button>
    </div>
    {waitingForAcquisition && !applied ? <p role="status" className="text-xs text-muted">Your Fox purchase is pending confirmation. The holder benefit is not applied yet.</p> : null}
    {!listing ? <p className="text-xs text-muted">{category.listingAvailability === "unavailable" ? "Couldn’t verify available listings. Retry fee history or view the collection." : "No supported non-self listing is available on Aggro right now."}</p> : listing.venue !== "aggro" ? <p className="text-xs text-muted">This listing is not supported for buying on Aggro.</p> : !access?.canBuy ? <p className="text-xs text-muted">{access?.ownAccount ? "This listing belongs to your wallet." : access?.buyDisabledReason ?? "This listing is not available to buy."}</p> : null}
    <details className="text-xs text-muted"><summary className="w-fit cursor-pointer">How savings work</summary><p className="mt-2 max-w-lg">Ownership is checked for each quote. More Foxes do not multiply savings. With a verified stake identity, your first purchase unlocks savings after confirmation, on a later transaction.</p></details>
    <TxConfirmDrawer open={Boolean(pending)} intent={pending} confirmLabel="Confirm Fox purchase" returnFocusRef={waitingForAcquisition || unavailable ? section : buyButton} onPending={setAcquisitionPending} onConfirmed={onRefresh} onClose={() => { setPending(null); }} />
  </div>;
}

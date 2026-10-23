"use client";

import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { ArrowRightLeft, RefreshCw } from "lucide-react";
import { listIntent, readAppNetwork, unlistIntent } from "@aggro/tx";
import { VENUE_LABEL, type Listing, type TxIntent } from "@aggro/types";
import type { StagedRecoveryProof } from "@aggro/tx/staged-recovery";
import { Drawer } from "./drawer";
import { Button } from "./ui/button";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { useWalletSession } from "./wallet-session";
import { useTradingUnavailable } from "./trading-status";
import { connectedNetworkError, listingAccessForSession } from "@/lib/listing-access";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { publicAPI } from "@/lib/public-api";
import { parseAdaAmount } from "@/lib/sanitize";
import { forgetPending, pendingTransaction, retryPending } from "@/lib/pending-transaction";
import { sameIntentAction, type SubmissionObserver, type ObservedIntentSubmission } from "@/lib/submit-intent";
import { clearStagedMigration, createStagedMigration, readStagedMigration, stagedMigrationOwner, stagedPendingBody, stagedPrice, STAGED_MIGRATION_CHANGED, updateStagedMigration, type StagedMigration, type StagedBody } from "@/lib/staged-migration";

function priceInAda(value: string): string {
  if (!stagedPrice(value)) return "";
  return (BigInt(value) / 1_000_000n).toString() + "." + (BigInt(value) % 1_000_000n).toString().padStart(6, "0");
}

type Props = { listing: Listing; compact?: boolean; preferMigrate?: boolean; onActiveChange?: (active: boolean) => void };
export function StagedMigrationControl(props: Props) {
  const session = useWalletSession();
  return <WalletStagedMigration key={walletSessionKey(session)} {...props} />;
}

function WalletStagedMigration({ listing, compact, preferMigrate, onActiveChange }: Props) {
  const session = useWalletSession();
  const network = readAppNetwork();
  const networkError = connectedNetworkError(session);
  const tradingError = useTradingUnavailable();
  const eligible = listingAccessForSession(listing, session).canStagedMigrate;
  const [record, setRecord] = useState<StagedMigration | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const [review, setReview] = useState<{ kind: "recovery" | "listing"; intent: TxIntent } | null>(null);
  const [busy, setBusy] = useState(false);
  const [proof, setProof] = useState<StagedRecoveryProof | null>(null);
  const [ada, setAda] = useState("");
  const priceId = useId();
  const active = useRef(true), attempt = useRef(false);
  const trigger = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => { active.current = true; return () => { active.current = false; }; }, []);

  useEffect(() => {
    const load = () => {
      try {
        const next = readStagedMigration(listing.asset.unit, network);
        setRecord(next && stagedMigrationOwner(next, session) ? next : null);
      } catch (cause) { setError(cause instanceof Error ? cause.message : "Saved migration is unavailable."); }
      setLoaded(true);
    };
    load();
    window.addEventListener(STAGED_MIGRATION_CHANGED, load);
    return () => window.removeEventListener(STAGED_MIGRATION_CHANGED, load);
  }, [listing.asset.unit, network, session]);
  useEffect(() => { onActiveChange?.(Boolean(record && !record.complete)); return () => onActiveChange?.(false); }, [record, onActiveChange]);

  const guard = useCallback(() => {
    if (!active.current || networkError) throw new Error(networkError ?? "The wallet session changed. Resume and review this action again.");
  }, [networkError]);
  const current = useCallback((expected: StagedMigration) => {
    const value = readStagedMigration(expected.source.asset.unit, network);
    if (!value || value.id !== expected.id || !stagedMigrationOwner(value, session)) throw new Error("Migration or wallet changed. Resume its current progress.");
    return value;
  }, [network, session]);

  const adoptPending = useCallback(async (saved: StagedMigration) => {
    if (saved.listing || saved.recovery && !saved.recovered) return saved;
    const candidates = [...new Set([session.address, ...session.addresses])].flatMap(address => {
      const pending = address ? pendingTransaction(address) : null;
      const candidate = pending ? stagedPendingBody(saved, pending) : null;
      return candidate && pending ? [{ ...candidate, pendingRequest: pending.request }] : [];
    });
    if (!candidates.length) return saved;
    if (new Set(candidates.map(candidate => candidate.body.hash)).size !== 1) throw new Error("Multiple signed transactions need ledger checks before another migration signature.");
    const candidate = candidates[0]!;
    const helper = await import("@aggro/tx/staged-recovery");
    guard(); current(saved);
    if (candidate.kind === "recovery") {
      const request = candidate.pendingRequest;
      const intent = typeof request === "object" && request !== null && "intent" in request ? request.intent : undefined;
      const recoveryReview = helper.stagedRecoveryReview({ ...candidate.body, listing: saved.source, network, intent });
      const recovery = { ...candidate.body, ...(recoveryReview ? { recoveryReview } : {}) };
      helper.deriveStagedRecoveryProof({ ...recovery, listing: saved.source, network });
      return updateStagedMigration(saved, { recovery });
    }
    if (!saved.recovery) throw new Error("Recovery evidence is missing.");
    const output = helper.deriveStagedRecoveryProof({ ...saved.recovery, listing: saved.source, network });
    if (candidate.sourceIndex !== output.returnedUtxo.index) throw new Error("Saved listing does not use the exact recovered output.");
    return updateStagedMigration(saved, { listing: candidate.body, priceLovelace: candidate.priceLovelace });
  }, [current, guard, network, session]);

  /** Exact node output proves confirmation; Kupo's wallet-output view may lag. */
  const check = useCallback(async (expected: StagedMigration): Promise<StagedRecoveryProof | null> => {
    guard();
    const saved = await adoptPending(current(expected));
    if (saved.listing) {
      const status = await publicAPI.transactionStatus({ path: { hash: saved.listing.hash }, deadlineMs: 5000 });
      guard(); current(saved);
      if (status.txHash === saved.listing.hash && status.confirmed) {
        forgetPending(saved.listing.wallet.changeAddress, saved.listing.hash);
        updateStagedMigration(saved, { complete: true });
        return null;
      }
      const recovery = await publicAPI.recoverTransaction({ path: { hash: saved.listing.hash }, body: { cbor: saved.listing.cbor }, deadlineMs: 5000 });
      guard(); current(saved);
      if (recovery.txHash === saved.listing.hash && recovery.expiredUnspent) {
        forgetPending(saved.listing.wallet.changeAddress, saved.listing.hash);
        updateStagedMigration(saved, { listing: undefined });
        setNotice("The listing expired without spending its inputs. Recovery is retained; review a fresh Aggro listing.");
      } else setNotice("The Aggro listing is still unresolved. Check its status or retry the saved signed transaction.");
      return null;
    }
    if (!saved.recovery) return null;
    const helper = await import("@aggro/tx/staged-recovery");
    const expectedOutput = helper.deriveStagedRecoveryProof({ ...saved.recovery, listing: saved.source, network });
    guard(); current(saved);
    const rows = await publicAPI.utxos({ body: { refs: [expectedOutput.returnedUtxo] }, deadlineMs: 8000 });
    guard(); current(saved);
    if (!rows.length) {
      const recovery = await publicAPI.recoverTransaction({ path: { hash: saved.recovery.hash }, body: { cbor: saved.recovery.cbor }, deadlineMs: 5000 });
      guard(); current(saved);
      if (recovery.txHash === saved.recovery.hash && recovery.expiredUnspent) {
        forgetPending(saved.recovery.wallet.changeAddress, saved.recovery.hash);
        updateStagedMigration(saved, { recovery: undefined, recovered: false });
        setNotice("The recovery expired without spending its inputs. Review recovery again before a new signature.");
      } else setNotice(saved.recovered ? "The recovered output is no longer available. Refresh ownership before listing; completed recovery remains saved." : "The exact recovery output is not available yet. Keep checking; another recovery will not be signed.");
      setProof(null);
      return null;
    }
    const wallet = { changeAddress: session.address!, addresses: session.addresses };
    helper.assertStagedRecoveryOutput(expectedOutput, rows, network, wallet);
    if (!session.refreshUtxos) throw new Error("Reconnect your wallet to refresh the recovered output.");
    const owned = await session.refreshUtxos();
    guard(); current(saved);
    helper.verifyStagedWalletOutput(expectedOutput, owned, network, wallet);
    forgetPending(saved.recovery.wallet.changeAddress, saved.recovery.hash);
    updateStagedMigration(saved, { recovered: true });
    setProof(expectedOutput);
    setError(null);
    setNotice(null);
    return expectedOutput;
  }, [guard, current, network, session, adoptPending]);

  const work = useCallback(async (action: () => Promise<void>) => {
    if (attempt.current) return;
    attempt.current = true; setBusy(true); setError(null); setNotice(null);
    try { guard(); await action(); }
    catch (cause) { if (active.current) setError(cause instanceof Error ? cause.message : "Migration status is unavailable."); }
    finally { if (active.current) { attempt.current = false; setBusy(false); } }
  }, [guard]);

  const observe = async (submission: ObservedIntentSubmission, persist: boolean) => {
    if (!record || !review) throw new Error("Migration review is unavailable. No submission was attempted.");
    const saved = current(record);
    const signed: StagedBody = { hash: submission.hash, cbor: submission.cbor, wallet: { changeAddress: submission.wallet.changeAddress, addresses: [...submission.wallet.addresses] } };
    // Bookkeeping remains durable even when the wallet changes in its prompt.
    // It never starts another signature or authorizes a transaction by itself.
    if (review.kind === "recovery") {
      if (!sameIntentAction(unlistIntent([saved.source]), submission.intent) || saved.recovery && saved.recovery.hash !== signed.hash) throw new Error("Signed recovery differs from the saved source.");
      const helper = await import("@aggro/tx/staged-recovery");
      const recoveryReview = helper.stagedRecoveryReview({ ...signed, listing: saved.source, network, intent: submission.intent });
      if (recoveryReview) signed.recoveryReview = recoveryReview;
      helper.deriveStagedRecoveryProof({ ...signed, listing: saved.source, network });
      if (persist) updateStagedMigration(saved, { recovery: signed });
    } else {
      const spec = submission.intent.build;
      if (!saved.recovered || !saved.recovery || spec?.action !== "list" || spec.items.length !== 1 || spec.items[0]?.unit !== saved.source.asset.unit || spec.items[0].priceLovelace !== saved.priceLovelace || submission.intent.venue !== "aggro") throw new Error("Signed listing differs from the separate Aggro review.");
      const helper = await import("@aggro/tx/staged-recovery");
      const returned = helper.deriveStagedRecoveryProof({ ...saved.recovery, listing: saved.source, network }).returnedUtxo;
      if (spec.items[0].sourceUtxo?.txHash !== returned.txHash || spec.items[0].sourceUtxo.index !== returned.index || saved.listing && saved.listing.hash !== signed.hash) throw new Error("Aggro listing must consume the exact recovered output.");
      if (persist) updateStagedMigration(saved, { listing: signed });
    }
  };
  const observer: SubmissionObserver = { beforeSign: submission => observe(submission, false), onSigned: submission => observe(submission, true) };

  const start = () => {
    setError(null); setProof(null); setOpen(true);
    void work(async () => {
      const saved = readStagedMigration(listing.asset.unit, network);
      if (saved) {
        if (!stagedMigrationOwner(saved, session)) throw new Error("Connect the wallet that controls the original recovery owner.");
        setAda(priceInAda(saved.priceLovelace));
        if (!saved.complete) await check(saved);
      } else {
        if (!eligible || tradingError) throw new Error(tradingError ?? "This contract's recovery is not verified for this wallet.");
        const nativePrice = listing.nativePrice || listing.priceAssets?.length || listing.marketOrder?.obligations.some(row => row.exact.assets?.length || row.wildcards?.length);
        const next = createStagedMigration(listing, network, !nativePrice && stagedPrice(listing.priceLovelace) ? listing.priceLovelace : "");
        setAda(priceInAda(next.priceLovelace));
        await check(next);
      }
    });
  };
  const parsed = parseAdaAmount(ada);
  const reviewStep = (kind: "recovery" | "listing") => void work(async () => {
    if (!record || !("lovelace" in parsed) || tradingError) throw new Error(tradingError ?? "Choose a valid Aggro price.");
    const saved = current(record);
    if (saved.listing || kind === "recovery" && saved.recovery) throw new Error("Check the saved signed transaction before another review.");
    const updated = updateStagedMigration(saved, { priceLovelace: parsed.lovelace.toString() });
    if (kind === "recovery") {
      setReview({ kind, intent: unlistIntent([updated.source]) });
    } else {
      const verified = await check(updated);
      guard();
      if (!verified) return;
      setReview({ kind, intent: listIntent([{ name: updated.source.name, unit: updated.source.asset.unit, quantity: "1", chain: "cardano", priceLovelace: updated.priceLovelace, sourceUtxo: verified.returnedUtxo }]) });
    }
  });
  const retry = () => void work(async () => {
    if (!record) return;
    const saved = current(record), signed = saved.listing ?? saved.recovery;
    if (!signed) return;
    const pending = pendingTransaction(signed.wallet.changeAddress);
    if (!pending || pending.kind !== "market" || pending.hash !== signed.hash) throw new Error("The saved signed transaction is unavailable. Check its original hash; a replacement will not be signed.");
    await retryPending(pending);
    guard();
    setNotice("Saved signed transaction resent. Check its ledger status before continuing.");
  });
  const finishReview = (hash?: string) => {
    if (!record || !active.current) return;
    const saved = current(record);
    if (saved.listing && saved.listing.hash === hash) updateStagedMigration(saved, { complete: true });
    else void work(async () => { await check(saved); });
  };
  const leave = () => {
    if (!record) return;
    try { clearStagedMigration(record); setOpen(false); setProof(null); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Migration could not be closed."); }
  };

  if (!eligible && !record && !error) return null;
  return <div className="min-w-0 space-y-2" data-testid="staged-migration-control">
    <Button ref={trigger} type="button" variant={preferMigrate ? "primary" : "secondary"} className={compact ? "max-w-full whitespace-normal px-2.5 py-1 text-xs" : "max-w-full whitespace-normal px-4 py-2 text-sm"} disabled={!loaded || Boolean(networkError || tradingError)} onClick={start}>
      <ArrowRightLeft className="size-4 shrink-0" aria-hidden="true" />{record ? "Resume Aggro migration" : "Migrate in two steps"}
    </Button>
    {error && !open ? <p role="alert" className="break-words text-xs text-danger">{error}</p> : null}
    <Drawer open={open && !review} onClose={() => { if (!busy) setOpen(false); }} title="Recover, then list on Aggro" testId="staged-migration-drawer" returnFocusRef={trigger} footer={<div className="space-y-2">
      {error || networkError || tradingError ? <p role="alert" className="break-words text-sm text-danger">{networkError ?? tradingError ?? error}</p> : null}
      {notice ? <p role="status" className="break-words text-sm text-muted">{notice}</p> : null}
      {record?.complete ? <Button type="button" variant="primary" className="w-full" onClick={leave}>Done</Button> : record?.listing || record?.recovery && !proof ? <>
        <Button type="button" variant="primary" className="w-full" disabled={busy || Boolean(networkError)} onClick={() => void work(async () => { if (record) await check(record); })}><RefreshCw className="size-4 shrink-0" aria-hidden="true" />{busy ? "Checking…" : record.listing ? "Check Aggro listing" : "Check recovery and wallet"}</Button>
        <Button type="button" className="w-full" disabled={busy || Boolean(networkError || tradingError)} onClick={retry}>Retry saved signed transaction</Button>
      </> : <>
        <Button type="button" variant="primary" className="w-full" disabled={busy || !("lovelace" in parsed) || !record || Boolean(networkError || tradingError)} onClick={() => reviewStep(proof ? "listing" : "recovery")}>{busy ? "Checking…" : proof ? "Review Aggro listing" : "Review recovery"}</Button>
        <Button type="button" className="w-full" disabled={busy || !record} onClick={leave}>{proof ? "Keep NFT in my wallet" : "Cancel migration"}</Button>
      </>}
    </div>}>
      <div className="min-w-0 space-y-3">
        <p className="break-words text-sm">{record?.source.name ?? listing.name}</p>
        <ol className="list-decimal space-y-2 pl-5 text-sm text-muted"><li>Recover from {VENUE_LABEL[record?.source.venue ?? listing.venue]} to your wallet. This needs its own confirmation and network fee.</li><li>After recovery confirms and your wallet refreshes, review a separate Aggro listing with current royalties and service fee. Listing needs another explicit confirmation.</li></ol>
        {record?.recovery ? <p className="break-all text-xs" data-testid="staged-recovery-hash">Recovery: {record.recovery.hash}</p> : null}
        {record?.recovered ? <p role="status" className="text-sm">Recovery is retained. {proof ? "The exact returned output is confirmed and refreshed in your wallet." : "Refresh the exact returned output before listing."}</p> : null}
        {record?.listing ? <p className="break-all text-xs">Aggro listing: {record.listing.hash}</p> : null}
        {record?.complete ? <p role="status" className="text-sm">Your separate Aggro listing is confirmed.</p> : !record?.listing && (!record?.recovery || proof) ? <div className="space-y-2"><label htmlFor={priceId} className="block text-sm">New Aggro price (ADA)</label><input id={priceId} inputMode="decimal" className="min-h-11 w-full min-w-0 rounded-xl border border-border bg-background px-3 py-2 text-sm" value={ada} onChange={event => setAda(event.target.value)} disabled={busy} aria-invalid={"error" in parsed || undefined} />{"error" in parsed && ada ? <p role="alert" className="text-xs text-danger">{parsed.error}</p> : null}</div> : null}
        <p className="text-xs text-muted">Progress is saved in this browser tab. Closing a review preserves completed recovery. New listings and offers are created only on Aggro.</p>
      </div>
    </Drawer>
    <TxConfirmDrawer open={Boolean(review)} intent={review?.intent ?? null} confirmLabel={review?.kind === "recovery" ? "Confirm recovery" : "Confirm Aggro listing"} onClose={() => { setReview(null); setOpen(true); }} submissionObserver={observer} onConfirmed={finishReview} returnFocusRef={trigger} />
  </div>;
}

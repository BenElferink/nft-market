"use client";

import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import Link from "next/link";
import { refreshWalletBenefits, skipHolderBenefits } from "@/lib/holder-benefits";
import { useFeeQuote } from "@/lib/use-fee-quote";
import { sameIntentAction } from "@/lib/submit-intent";
import type { TxIntent } from "@aggro/types";
import { Drawer } from "@/components/drawer";
import { FeeBreakdown } from "@/components/fee-breakdown";
import { useToast } from "@/components/toast";
import { useWalletSession } from "@/components/wallet-session";
import { connectedNetworkError } from "@/lib/listing-access";
import { hideIntentListings } from "@/lib/spent-listings";
import { useTradingUnavailable } from "@/components/trading-status";
import { pendingTransaction, pendingConfirmed, type PendingTransaction, ExpiredSubmissionError, retryPending } from "@/lib/pending-transaction";

function checkoutNotes(notes: string[]): string[] {
  return notes.filter((note) => !/third-party/i.test(note) && !/redeemer/i.test(note));
}

function ConfirmBody({ intent }: { intent: TxIntent }) {
  const notes = checkoutNotes(intent.notes);
  return (
    <div className="space-y-3">
      <p className="text-sm text-muted">{intent.description}</p>
      {intent.build?.action === "accept-offer" ? <p className="break-all text-sm" data-testid="confirm-asset-unit">NFT to sell: {intent.build.listing?.asset.unit ?? intent.build.assetUnit}</p> : null}
      <FeeBreakdown intent={intent} collapsible={false} />
      {notes.length ? (
        <ul data-testid="tx-confirm-notes" className="space-y-1 text-sm text-muted">
          {notes.map((note) => (
            <li key={note}>{note}</li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

export function TxConfirmDrawer({
  open,
  onClose,
  intent,
  confirmLabel,
  onPending,
  returnFocusRef,
}: {
  open: boolean;
  onClose: () => void;
  intent: TxIntent | null;
  confirmLabel: string;
  onPending?: () => void;
  returnFocusRef?: RefObject<HTMLElement | null>;
}) {
  const session = useWalletSession();
  const toast = useToast();
  const networkError = connectedNetworkError(session);
  const tradingError = useTradingUnavailable();
  const [busy, setBusy] = useState(false);
  const attempt = useRef(false);
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState<string | null>(null);

  const fee = useFeeQuote(intent, open && !networkError);
  const reviewed = fee.intent;
  const quoteError = fee.error;

  const finishPending = useCallback((entry: PendingTransaction) => {
    setPending(null);
    if (intent && entry.kind === "market" && sameIntentAction((entry.request as { intent?: TxIntent }).intent, intent)) {
      toast.ok(`Transaction confirmed (${entry.hash}).`);
      hideIntentListings(intent);
      refreshWalletBenefits(session);
      onClose();
    } else setError("Previous transaction confirmed. Review this action again.");
  }, [intent, toast, onClose, session]);

  const confirm = useCallback(async () => {
    if (!reviewed || attempt.current || networkError || tradingError) return;
    attempt.current = true;
    setError(null);
    setBusy(true);
    try {
      if (pending) {
        const entry = session.address ? pendingTransaction(session.address) : null;
        if (!entry) throw new Error("Recovery record is unavailable. Check the transaction hash before another signature.");
        if (await pendingConfirmed(entry)) finishPending(entry);
        return;
      }
      const result = await session.submitIntent(reviewed);
      if (result.status === "need-wallet") {
        session.openConnect({ chain: "cardano" });
        return;
      }
      if (result.status === "error") {
        setError(result.message);
        toast.error(result.message);
        return;
      }
      if (result.status === "pending") { setPending(result.message); onPending?.(); return; }
      setPending(null);
      toast.ok(result.message);
      hideIntentListings(reviewed);
      onClose();
    } catch (cause) {
      if (cause instanceof ExpiredSubmissionError) setPending(null);
      setError(cause instanceof Error ? cause.message : "Transaction status is unavailable.");
    } finally {
      attempt.current = false;
      setBusy(false);
    }
  },[reviewed,networkError,tradingError,session,toast,onClose,pending,finishPending,onPending]);

  const retrySigned = async () => {
    if (attempt.current || !session.address) return;
    attempt.current = true; setBusy(true); setError(null);
    try {
      const entry = pendingTransaction(session.address);
      if (!entry) throw new Error("Recovery record is unavailable. Check the transaction hash before another signature.");
      setPending(await retryPending(entry));
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Signed transaction retry failed."); }
    finally { attempt.current = false; setBusy(false); }
  };

  useEffect(() => {
    if (!pending || busy || !open || !session.address) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout>;
    const address = session.address;
    async function poll() {
      try {
        const entry = pendingTransaction(address);
        if (entry && await pendingConfirmed(entry) && !cancelled) {
          finishPending(entry);
          return;
        }
      } catch (cause) {
        if (cause instanceof ExpiredSubmissionError && !cancelled) {
          setPending(null); setError(cause.message); return;
        }
      }
      if (!cancelled) timer = setTimeout(() => void poll(), 5000);
    }
    timer = setTimeout(() => void poll(), 5000);
    return () => { cancelled = true; clearTimeout(timer); };
  }, [pending, busy, open, session.address, finishPending]);

  return (
    <Drawer
      open={open && Boolean(intent)}
      onClose={() => {
        if (busy) return;
        setError(null);
        onClose();
      }}
      title={confirmLabel}
      kicker="Review"
      testId="tx-confirm-drawer"
      returnFocusRef={returnFocusRef}
      footer={
        <div className="space-y-3">
          {pending ? <><p role="status" className="break-all text-sm text-muted">{pending}</p><button type="button" className="btn-secondary w-full rounded-full px-4 py-2.5 text-sm" disabled={busy} onClick={() => void retrySigned()}>Retry previous signed transaction</button></> : null}
          {networkError || tradingError || error || quoteError ? (
            <p data-testid="tx-confirm-error" className="text-sm text-danger" role="alert">
              {networkError ?? tradingError ?? error ?? quoteError}
            </p>
          ) : null}
          {quoteError || error && reviewed?.feeQuote ? <button type="button" className="btn-ghost w-full px-3 py-2 text-sm" onClick={() => {setError(null);refreshWalletBenefits(session);fee.refresh();}}>Refresh service fee and review again</button> : null}
          {quoteError ? <button type="button" className="btn-ghost w-full px-3 py-2 text-sm" onClick={() => { skipHolderBenefits(session); setError(null); fee.refresh(); }}>Continue at loyalty fee without holder benefit</button> : null}
          <button
            type="button"
            data-testid="tx-confirm"
            className="btn-primary w-full rounded-full px-4 py-2.5 text-sm"
            disabled={busy || (!pending && !reviewed) || Boolean(networkError || tradingError)}
            onClick={() => {
              void confirm();
            }}
          >
            {busy ? "Working…" : pending ? "Check transaction status" : confirmLabel}
          </button>
        </div>
      }
    >
      {reviewed ? <ConfirmBody intent={reviewed} /> : !quoteError ? <p role="status">Checking your current service fee…</p> : null}
      {reviewed?.feeQuote ? <p className="mt-3 text-sm text-muted">Current fee tier: {reviewed.feeQuote.tier}. This quote expires in a few minutes; an expired quote requires a fresh review.</p> : null}
      {reviewed?.feeQuote?.holderCategories?.length ? <p className="mt-2 text-sm text-muted">Holder benefits applied: {reviewed.feeQuote.holderCategories.join(", ")}. Final service fee: {Number(reviewed.feeQuote.serviceLovelace) / 1_000_000} ADA.</p> : null}
      {session.address ? <Link className="mt-3 inline-block text-sm underline" href="/discounts" onClick={onClose}>Your Aggro fees and progress</Link> : null}
    </Drawer>
  );
}

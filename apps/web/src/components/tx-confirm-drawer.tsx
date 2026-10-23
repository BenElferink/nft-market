"use client";

import { RefreshCw, ArrowRight, Wallet, SearchCheck, LoaderCircle } from "lucide-react";

import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import Link from "next/link";
import { Button } from "@/components/ui/button";
import { refreshWalletBenefits, skipHolderBenefits } from "@/lib/holder-benefits";
import { useFeeQuote } from "@/lib/use-fee-quote";
import { intentHasForeignOrders } from "@aggro/tx";
import { sameIntentAction, type SubmissionObserver } from "@/lib/submit-intent";
import { walletSessionKey } from "@/lib/wallet-session-key";
import type { TxIntent } from "@aggro/types";
import { Drawer } from "@/components/drawer";
import { FeeBreakdown } from "@/components/fee-breakdown";
import { FeeReceiptNotice } from "@/components/fee-receipt-notice";
import { useToast } from "@/components/toast";
import { useWalletSession } from "@/components/wallet-session";
import { connectedNetworkError } from "@/lib/listing-access";
import { hideIntentListings } from "@/lib/spent-listings";
import { useTradingUnavailable } from "@/components/trading-status";
import { pendingMessage, pendingTransaction, pendingConfirmed, type PendingTransaction, ExpiredSubmissionError, retryPending } from "@/lib/pending-transaction";

import {CnftEscrowBatchReview} from "./cnft-escrow-batch-review";
import { CnftAuctionReview } from "./cnft-auction-review";
import { JpgOwnerCancelReview } from "./jpg-owner-cancel-review";

function checkoutNotes(notes: string[]): string[] {
  return notes.filter((note) => !/third-party/i.test(note) && !/redeemer/i.test(note));
}

function ConfirmBody({ intent }: { intent: TxIntent }) {
  const notes = checkoutNotes(intent.notes);
  return (
    <div className="space-y-3">
      <p className="text-sm text-muted">{intent.description}</p>
      {intent.build?.action === "accept-offer" && (intent.build.listing || intent.build.assetUnit) ? <p className="break-all text-sm" data-testid="confirm-asset-unit">{intent.build.listing?.marketOrder ? <>Selected source: {intent.build.listing.utxo.txHash}#{intent.build.listing.utxo.index}</> : <>NFT to sell: {intent.build.listing?.asset.unit ?? intent.build.assetUnit}</>}</p> : null}
      {intent.build?.action === "settle-auction" ? <CnftAuctionReview listing={intent.build.auction} intent={intent} /> : null}
      <CnftEscrowBatchReview intent={intent}/>
      <JpgOwnerCancelReview intent={intent}/>
      <FeeBreakdown intent={intent} collapsible={false} />
      <FeeReceiptNotice intent={intent} />
      {intent.build?.action === "list" && intent.build.items[0]?.sourceUtxo ? <p className="break-words text-sm" data-testid="staged-list-terms">Recovered NFT output: {intent.build.items[0].sourceUtxo.txHash}#{intent.build.items[0].sourceUtxo.index}. Royalty ceiling: {Number(intent.build.items[0].maxRoyaltyBps) / 100}%.</p> : null}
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

type TxConfirmDrawerProps = {
  open: boolean;
  onClose: () => void;
  intent: TxIntent | null;
  confirmLabel: string;
  onPending?: (pending: boolean) => void;
  onConfirmed?: (hash?: string) => void;
  submissionObserver?: SubmissionObserver;
  returnFocusRef?: RefObject<HTMLElement | null>;
};

export function TxConfirmDrawer(props: TxConfirmDrawerProps) {
  const session = useWalletSession();
  const identity = walletSessionKey(session);
  return <WalletTxConfirmDrawer key={identity} {...props} />;
}

function WalletTxConfirmDrawer({ open, onClose, intent, confirmLabel, onPending, onConfirmed, submissionObserver, returnFocusRef }: TxConfirmDrawerProps) {
  const session = useWalletSession();
  const toast = useToast();
  const networkError = connectedNetworkError(session);
  const tradingError = useTradingUnavailable();
  const [busy, setBusy] = useState(false);
  const attempt = useRef(false);
  const active = useRef(true);
  const visible = useRef(open);
  useLayoutEffect(() => {
    active.current = true;
    return () => { active.current = false; };
  }, []);
  useLayoutEffect(() => { visible.current = open; }, [open]);
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState<string | null>(null);

  const fee = useFeeQuote(intent, open && !networkError);
  const reviewed = fee.intent;
  const quoteError = fee.error;

  // A keyed wallet scope also fences away-and-back switches: the old instance
  // stays inactive even when a new instance has the same wallet identity.
  useEffect(() => {
    let cancelled = false;
    void Promise.resolve().then(() => {
      if (cancelled || !active.current) return;
      setError(null);
      if (!open || !session.address) return;
      try {
        const entry = pendingTransaction(session.address);
        if (entry) setPending(pendingMessage(entry.hash));
      } catch (cause) {
        setPending("Saved transaction recovery requires attention before another signature.");
        setError(cause instanceof Error ? cause.message : "Transaction recovery is unavailable.");
      }
    });
    return () => { cancelled = true; };
  }, [open, session.address]);

  const finishPending = useCallback((entry: PendingTransaction) => {
    if (!active.current || entry.wallet !== session.address) return;
    setPending(null);
    if (intent && entry.kind === "market" && sameIntentAction((entry.request as { intent?: TxIntent }).intent, intent)) {
      toast.ok(`Transaction confirmed (${entry.hash}).`);
      hideIntentListings(intent);
      refreshWalletBenefits(session);
      onPending?.(false);
      onConfirmed?.(entry.hash);
      onClose();
    } else setError("Previous transaction confirmed. Review this action again.");
  }, [intent, toast, onClose, onPending, onConfirmed, session]);

  const confirm = useCallback(async () => {
    if ((!reviewed && !pending) || attempt.current || networkError || tradingError) return;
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
      if (!reviewed) return;
      const result = submissionObserver ? await session.submitIntent(reviewed, submissionObserver) : await session.submitIntent(reviewed);
      if (!active.current) return;
      if (result.status === "need-wallet") {
        if (visible.current) session.openConnect({ chain: "cardano" });
        return;
      }
      if (result.status === "error") {
        if (visible.current) { setError(result.message); toast.error(result.message); }
        return;
      }
      if (result.status === "pending") { setPending(result.message); onPending?.(true); return; }
      setPending(null);
      toast.ok(result.message);
      hideIntentListings(reviewed);
      onPending?.(false);
      onConfirmed?.(result.hash);
      onClose();
    } catch (cause) {
      if (!active.current) return;
      if (cause instanceof ExpiredSubmissionError) { setPending(null); onPending?.(false); }
      if (visible.current) setError(cause instanceof Error ? cause.message : "Transaction status is unavailable.");
    } finally {
      if (active.current) { attempt.current = false; setBusy(false); }
    }
  },[reviewed,networkError,tradingError,session,toast,onClose,pending,finishPending,onPending,onConfirmed,submissionObserver]);

  const retrySigned = async () => {
    if (attempt.current || !session.address) return;
    attempt.current = true; setBusy(true); setError(null);
    try {
      const entry = pendingTransaction(session.address);
      if (!entry) throw new Error("Recovery record is unavailable. Check the transaction hash before another signature.");
      const message = await retryPending(entry);
      if (active.current) setPending(message);
    } catch (cause) { if (active.current && visible.current) setError(cause instanceof Error ? cause.message : "Signed transaction retry failed."); }
    finally { if (active.current) { attempt.current = false; setBusy(false); } }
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
          setPending(null); onPending?.(false); setError(cause.message); return;
        }
      }
      if (!cancelled) timer = setTimeout(() => void poll(), 5000);
    }
    timer = setTimeout(() => void poll(), 5000);
    return () => { cancelled = true; clearTimeout(timer); };
  }, [pending, busy, open, session.address, finishPending, onPending]);

  return (
    <Drawer
      open={open && Boolean(intent)}
      onClose={() => {
        if (busy) return;
        setError(null);
        onClose();
      }}
      title={confirmLabel}
      testId="tx-confirm-drawer"
      returnFocusRef={returnFocusRef}
      footer={
        <div className="space-y-3">
          {pending ? <><p role="status" className="break-all text-sm text-muted">{pending}</p><Button type="button" className="w-full rounded-[var(--radius-control)] px-4 py-2.5 text-sm" disabled={busy} onClick={() => void retrySigned()}><RefreshCw className="size-4 shrink-0" aria-hidden="true" />Retry previous signed transaction</Button></> : null}
          {networkError || tradingError || error || quoteError ? (
            <p data-testid="tx-confirm-error" className="text-sm text-danger" role="alert">
              {networkError ?? tradingError ?? error ?? quoteError}
            </p>
          ) : null}
          {quoteError || error && reviewed?.build ? <Button type="button" className="w-full px-3 py-2 text-sm" onClick={() => {setError(null);refreshWalletBenefits(session);fee.refresh();}}><RefreshCw className="size-4 shrink-0" aria-hidden="true" />{intent && intentHasForeignOrders(intent) ? "Refresh transaction and review again" : "Refresh service fee and review again"}</Button> : null}
          {quoteError && fee.errorStage !== "terms" && intent?.aggroService ? <Button type="button" className="w-full px-3 py-2 text-sm" onClick={() => { skipHolderBenefits(session); setError(null); fee.refresh(); }}><ArrowRight className="size-4 shrink-0" aria-hidden="true" />Continue at loyalty fee without holder benefit</Button> : null}
          <Button
            type="button"
            data-testid="tx-confirm"
            variant="primary"
            className="w-full rounded-[var(--radius-control)] px-4 py-2.5 text-sm"
            disabled={busy || (!pending && !reviewed) || Boolean(networkError || tradingError)}
            onClick={() => {
              void confirm();
            }}
          >
            {busy ? <LoaderCircle className="size-4 shrink-0" aria-hidden="true" /> : pending ? <SearchCheck className="size-4 shrink-0" aria-hidden="true" /> : <Wallet className="size-4 shrink-0" aria-hidden="true" />}
            {busy ? "Working…" : pending ? "Check transaction status" : confirmLabel}
          </Button>
        </div>
      }
    >
      {fee.needsWallet ? <p className="text-sm text-muted">Connect your wallet to load current transaction terms.</p> : reviewed ? <ConfirmBody intent={reviewed} /> : !quoteError ? <p role="status">{intent && intentHasForeignOrders(intent) ? "Checking current transaction terms…" : "Checking your current service fee…"}</p> : null}
      {reviewed?.feeQuote ? <p className="mt-3 text-sm text-muted">Current fee tier: {reviewed.feeQuote.tier}. This quote expires in a few minutes; an expired quote requires a fresh review.</p> : null}
      {reviewed?.feeQuote?.holderCategories?.length ? <p className="mt-2 text-sm text-muted">Holder benefits applied: {reviewed.feeQuote.holderCategories.join(", ")}. Final service fee: {Number(reviewed.feeQuote.serviceLovelace) / 1_000_000} ADA.</p> : null}
      {session.address ? <Link className="mt-3 inline-block text-sm underline" href="/discounts" onClick={onClose}>Your Aggro fees and progress</Link> : null}
    </Drawer>
  );
}

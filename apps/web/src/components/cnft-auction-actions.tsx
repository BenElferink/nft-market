"use client";

import { useEffect, useRef, useState } from "react";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { isChainLive, marketOrderCan } from "@aggro/types";
import { formatAda, readAppNetwork } from "@aggro/tx";
import { paymentKeyHashHex } from "@/lib/cardano-address";
import { publicAPI } from "@/lib/public-api";
import { useWalletSession } from "./wallet-session";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { NativeAssets } from "./native-assets";
import { CnftAuctionReview } from "./cnft-auction-review";

type Action = "collect-bids" | "close" | "emergency-close";
const titles: Record<Action, string> = { "collect-bids": "Collect selected bids", close: "Close auction", "emergency-close": "Emergency recovery" };

/** Existing orders only. Current ledger terms are checked again in preparation. */
export function CnftAuctionActions({ listing }: { listing: Listing }) {
  const session = useWalletSession();
  const [bids, setBids] = useState<Offer[]>([]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [cursor, setCursor] = useState<string | undefined>();
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [intent, setIntent] = useState<TxIntent | null>(null);
  const [spent, setSpent] = useState(false);
  const request = useRef<AbortController | null>(null);
  useEffect(() => () => request.current?.abort(), []);
  const ready = isChainLive("cardano") && readAppNetwork() === "mainnet" && marketOrderCan(listing, "settleAuction") && !spent;
  const connected = session.isConnected && session.connectedChain === "cardano" && session.networkId === 1;
  let emergency = false;
  try { emergency = Boolean(session.address && listing.auction?.emergencyKeyHash === paymentKeyHashHex(session.address)); } catch { /* A disconnected or foreign address has no Cardano authority. */ }
  const selectedBids = bids.filter(b => selected.has(b.id));
  async function load(next?: string) {
    request.current?.abort();
    const controller = new AbortController(); request.current = controller;
    setBusy(true); setError(null);
    try {
      const page = await publicAPI.auctionBids({ path: { id: listing.id }, query: next ? { cursor: next } : {}, signal: controller.signal });
      if (controller.signal.aborted) return;
      if (page.hasMore && !page.nextCursor) throw new Error("The next bid page is unavailable. Reload current bids.");
      setBids(old => [...new Map([...(next ? old : []), ...page.bids].map(b => [b.id, b])).values()]);
      if (!next) setSelected(new Set());
      setCursor(page.hasMore ? page.nextCursor : undefined); setLoaded(true);
    } catch (cause) { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "Current bids could not be loaded."); }
    finally { if (!controller.signal.aborted) setBusy(false); }
  }
  function review(action: Action) {
    if (!ready) return;
    if (!connected) { session.openConnect({ chain: "cardano" }); return; }
    if (action === "collect-bids" && (selectedBids.length === 0 || selectedBids.length > 16) || action === "emergency-close" && !emergency) return;
    setIntent({ kind: "settle-auction", chain: "cardano", venue: "cnftio", aggroService: false, description: titles[action], notes: [], payouts: [], build: { action: "settle-auction", auction: listing, auctionAction: action, ...(action === "collect-bids" ? { bids: selectedBids } : {}) } });
  }
  return <section className="min-w-0 space-y-3" aria-label="Existing CNFT auction" data-testid="cnft-auction-actions">
    <CnftAuctionReview listing={listing} />
    {spent ? <p role="status" className="text-sm">This auction output was consumed. Refresh to view its current state.</p> : null}
    {!ready && !spent ? <p className="text-sm text-muted">Auction actions require the mainnet market and its verified contract.</p> : null}
    {!connected ? <button type="button" className="btn-ghost px-3 py-2 text-sm" onClick={() => session.openConnect({ chain: "cardano" })} disabled={!ready}>Connect mainnet Cardano wallet</button> : null}
    <div className="flex flex-wrap gap-2">
      <button type="button" className="btn-ghost px-3 py-2 text-sm" onClick={() => void load()} disabled={busy || !ready}>{loaded ? "Reload current bids" : "Load current bids"}</button>
      <button type="button" className="btn-primary px-3 py-2 text-sm" disabled={!ready} onClick={() => review("close")}>Review close</button>
      {emergency ? <button type="button" className="btn-ghost px-3 py-2 text-sm" disabled={!ready} onClick={() => review("emergency-close")}>Review emergency recovery</button> : null}
    </div>
    {busy ? <p role="status" className="text-sm">Checking current auction bids…</p> : null}
    {error ? <p role="alert" className="break-words text-sm text-warning">{error}</p> : null}
    {loaded && !bids.length && !busy ? <p className="text-sm text-muted">No qualified live bids on the loaded page.</p> : null}
    {bids.length ? <fieldset className="min-w-0 space-y-2"><legend className="text-sm font-medium">Select up to 16 existing bids</legend>{bids.map(bid => <label key={bid.id} className="flex min-w-0 items-start gap-2 rounded-lg border border-border p-3 text-sm">
      <input type="checkbox" className="mt-1 shrink-0" checked={selected.has(bid.id)} disabled={spent || !selected.has(bid.id) && selected.size >= 16} onChange={event => setSelected(old => { const next = new Set(old); if (event.target.checked) next.add(bid.id); else next.delete(bid.id); return next; })} />
      <span className="min-w-0 space-y-1"><span className="block font-medium">{formatAda(bid.amountLovelace, "cardano")} ADA bid</span><span className="block break-all text-xs text-muted">{bid.offeror}</span><span className="block break-all text-xs text-muted">Source: {bid.utxo.txHash}#{bid.utxo.index}</span><NativeAssets assets={bid.auctionBid?.wantedValue.assets ?? []} label="Complete bid requested assets" />{bid.auctionBid?.wantedValue.lovelace !== "0" ? <span className="block text-xs">Requested ADA: {formatAda(bid.auctionBid?.wantedValue.lovelace ?? "0", "cardano")}</span> : null}</span>
    </label>)}</fieldset> : null}
    {cursor ? <button type="button" className="btn-ghost px-3 py-2 text-sm" disabled={busy || spent} onClick={() => void load(cursor)}>Load more bids</button> : null}
    {loaded ? <button type="button" className="btn-primary px-3 py-2 text-sm" disabled={!ready || !selectedBids.length || selectedBids.length > 16} onClick={() => review("collect-bids")}>Review collection ({selectedBids.length})</button> : null}
    <p className="text-xs text-muted">Collection updates the highest bid and keeps the advertised assets locked. Closing is a separate action after the batcher deadline. Larger selections may exceed the transaction budget; reduce the selection if preparation rejects it.</p>
    <TxConfirmDrawer open={intent !== null} intent={intent} onClose={() => setIntent(null)} confirmLabel={intent?.build?.action === "settle-auction" ? titles[intent.build.auctionAction] : "Confirm auction action"} onConfirmed={() => { setSpent(true); setSelected(new Set()); }} />
  </section>;
}

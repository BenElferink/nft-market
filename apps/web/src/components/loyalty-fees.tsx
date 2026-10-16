"use client";
import { useEffect, useRef, useState } from "react";
import { publicAPI } from "@/lib/public-api";
import { useWalletSession } from "./wallet-session";
import { loyaltyKey, loyaltyToken, loyaltyWallet, verifyLoyalty, forgetLoyaltyProof } from "@/lib/loyalty";
import { connectedNetworkError } from "@/lib/listing-access";

type Summary = Awaited<ReturnType<typeof publicAPI.loyaltySummary>>;
export function LoyaltyFees() {
  const session = useWalletSession();
  const key = loyaltyKey(session);
  const [result, setResult] = useState<{ key: string; data?: Summary; error?: string }>({ key: "" });
  const [revision, setRevision] = useState(0);
  const [verifyingKey, setVerifying] = useState<string | null>(null);
  const verifying = verifyingKey === key;
  const currentKey = useRef<string | null>(key);
  useEffect(() => {
    currentKey.current = key;
    return () => { currentKey.current = null; };
  }, [key]);
  const identity = JSON.stringify({address:session.address,stakeAddress:session.stakeAddress,networkId:session.networkId,addresses:session.address ? [session.address] : []});
  const connected = session.isConnected;
  const networkError = connectedNetworkError(session);
  useEffect(() => {
    if (!connected || networkError) return;
    const snapshot = JSON.parse(identity);
    let cancelled = false;
    Promise.resolve().then(() => publicAPI.loyaltySummary({ body: { wallet: loyaltyWallet(snapshot), sessionToken: loyaltyToken(snapshot) } }))
      .then(data => { if (!cancelled) setResult({ key, data }); })
      .catch(error => { if (!cancelled) setResult({ key, error: error instanceof Error ? error.message : "Fee history is unavailable." }); });
    return () => { cancelled = true; };
  }, [key, revision, networkError, identity, connected]);
  const summary = result.key === key ? result.data : undefined;
  const error = result.key === key ? result.error : undefined;
  async function verify() {
    setVerifying(key);
    try { await verifyLoyalty(session,()=>currentKey.current===key); if(currentKey.current===key)setRevision(value => value + 1); }
    catch (cause) { if(currentKey.current===key)setResult({ key, error: cause instanceof Error ? cause.message : "Identity verification failed." }); }
    finally { setVerifying(current=>current===key?null:current); }
  }
  function chooseBaseFees() {
    forgetLoyaltyProof(session);
    setResult({key:""});
    setRevision(value=>value+1);
  }
  return <section id="aggro-fees" aria-labelledby="aggro-fees-title" className="glass space-y-4 rounded-2xl p-4 sm:p-5">
    <div><h2 id="aggro-fees-title" className="text-lg font-semibold">Your Aggro fees</h2><p className="mt-1 text-sm text-muted">Every 100 confirmed qualifying transactions lowers your fees. Each batch counts once. Discounts apply to future transactions.</p></div>
    <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">{[[0,5,25],[100,4,20],[200,3,15],[300,2,10]].map(([threshold,fee,batch]) => <div key={threshold} className={`min-w-0 rounded-xl border p-3 ${summary && summary.confirmedCount >= threshold && (threshold === 300 || summary.confirmedCount < threshold + 100) ? "border-cardano" : "border-border"}`}><p className="text-xs text-muted">{threshold} transactions</p><p className="mt-1 font-semibold">{fee} ADA</p><p className="text-xs text-muted">{batch} ADA / 2–10 assets</p></div>)}</div>
    {!session.isConnected ? <button className="btn-primary rounded-full px-4 py-2 text-sm" onClick={() => session.openConnect({chain:"cardano"})}>Connect to see your fees</button> : networkError ? <p role="alert" className="text-sm text-danger">{networkError}</p> : error ? <div><p role="alert" className="text-sm text-danger">{error}</p><button className="btn-ghost mt-2 px-3 py-2 text-sm" onClick={() => setRevision(value => value + 1)}>Retry fee history</button>{session.canSignData ? <button disabled={verifying} className="btn-primary ml-2 rounded-full px-3 py-2 text-sm" onClick={() => void verify()}>{verifying ? "Verifying…" : "Verify wallet again"}</button> : null}<p className="mt-2 text-sm text-muted">Your earned progress is preserved. You can explicitly use base fees for this session until you verify again.</p><button type="button" className="btn-ghost mt-2 px-3 py-2 text-sm" onClick={chooseBaseFees}>Use base fees (5 / 25 ADA)</button></div> : !summary ? <p role="status" className="text-sm text-muted">Loading your fee history…</p> : <div className="space-y-2 text-sm">
      {summary.health === "healthy" ? <p><strong>{summary.confirmedCount}</strong> stable confirmed transactions · <strong>{summary.pendingCount}</strong> pending</p> : <p role="status">Confirmed history is temporarily unavailable. Progress will return when indexing is healthy.</p>}
      <div className="grid grid-cols-2 gap-3" aria-label="Your current service fees">
        <div className="rounded-xl border border-cardano/40 p-3"><p className="text-xs text-muted">Single transaction</p><p className="mt-1 text-2xl font-semibold">{Number(summary.currentFeeLovelace) / 1_000_000} ADA</p><p className="text-xs text-muted">1 asset</p></div>
        <div className="rounded-xl border border-cardano/40 p-3"><p className="text-xs text-muted">Batch transaction</p><p className="mt-1 text-2xl font-semibold">{Number(summary.currentBatchFeeLovelace) / 1_000_000} ADA</p><p className="text-xs text-muted">2–10 assets</p></div>
      </div>
      <p>Current tier: <strong>{summary.tier}</strong> · <strong>{Math.round((1 - Number(summary.currentFeeLovelace) / 5_000_000) * 100)}% reduction</strong> from base fees</p>
      {summary.nextFeeLovelace && summary.nextBatchFeeLovelace ? <p>Next fees: <strong>{Number(summary.nextFeeLovelace) / 1_000_000} ADA single</strong> · <strong>{Number(summary.nextBatchFeeLovelace) / 1_000_000} ADA batch</strong></p> : null}
      {summary.confirmedCount >= 300 ? <p>Lowest fees unlocked</p> : summary.health === "healthy" ? <><progress className="h-2 w-full" aria-label="Progress to next fee tier" max={100} value={summary.confirmedCount % 100} /><p>{summary.remainingToNextTier} confirmed {summary.remainingToNextTier === 1 ? "transaction" : "transactions"} to your next tier.</p></> : null}
      <p className="text-xs text-muted">Pending transactions count only after stable confirmation. Indexing and confirmation can delay progress.</p><button type="button" className="btn-ghost px-3 py-2 text-sm" onClick={() => setRevision(value=>value+1)}>Refresh fee history</button>
      {summary.health !== "healthy" ? <p role="status">Fee history is delayed or temporarily unavailable. Previously verified discounts are not silently replaced.</p> : null}
      {!summary.identityVerified ? <><p className="text-muted">Verify wallet ownership to use your confirmed history.</p>{session.canSignData ? <button disabled={verifying} onClick={() => void verify()} className="btn-primary rounded-full px-4 py-2">{verifying ? "Verifying…" : "Verify wallet for discounts"}</button> : <p>This wallet does not support identity proofs. Trading remains available at base fees.</p>}</> : <p className="text-up">Wallet ownership verified</p>}
    </div>}
  </section>;
}

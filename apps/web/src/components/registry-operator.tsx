"use client";

import { Button } from "@/components/ui/button";
import { PageIntro } from "@/components/page-intro";
import { ShieldCheck } from "lucide-react";
import { refreshWalletBenefits, ensureFreshHolderDiscovery, skipHolderBenefits } from "@/lib/holder-benefits";
import { loyaltyKey, loyaltyToken, loyaltyWallet } from "@/lib/loyalty";
import { useLayoutEffect, useRef, useState } from "react";
import type { components, Validation } from "@aggro/api";
import { pendingTransaction, pendingConfirmed, ExpiredSubmissionError, retryPending } from "@/lib/pending-transaction";
import { publicAPI } from "@/lib/public-api";
import { useWalletSession } from "@/components/wallet-session";
import { connectedNetworkError } from "@/lib/listing-access";

type Operation = components["schemas"]["RegistryOperation"];
type Request = components["schemas"]["RegistryRequest"];
type Prepared = { identity: string; request: Request; validation: Validation; feeQuote?: components["schemas"]["FeeQuote"] };

export function RegistryOperator({ policy = "" }: { policy?: string }) {
  const session = useWalletSession();
  return <RegistryDraft key={JSON.stringify([policy, session.isConnected, session.connectedChain, loyaltyKey(session)])} policy={policy} />;
}

function RegistryDraft({ policy }: { policy: string }) {
  const session = useWalletSession();
  const [action, setAction] = useState<Operation["action"]>(policy ? "update" : "initialize");
  const [policyId, setPolicy] = useState(policy);
  const [royaltyBps, setRoyalty] = useState("0");
  const [metadataHash, setMetadata] = useState("");
  const [predecessor, setPredecessor] = useState("");
  const [owner, setOwner] = useState("");
  const [storedPrepared, setPrepared] = useState<Prepared | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [submitted, setSubmitted] = useState<string | null>(null);
  const [outcomePending,setOutcomePending] = useState(false);
  const pending = useRef(false);
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => { active.current = false; };
  }, []);
  const networkError = connectedNetworkError(session);
  const prepared = storedPrepared?.identity === loyaltyKey(session) ? storedPrepared : null;

  function operation(): Operation {
    if (action === "initialize") return { action };
    const p = policyId.trim().toLowerCase();
    if (!/^[a-f0-9]{56}$/.test(p)) throw new Error("Enter a 28-byte collection policy in hexadecimal.");
    if (action === "transfer" || action === "claim") return { action, policyId: p, newOwnerAddress: owner.trim() };
    if (!/^[0-9]{1,5}$/.test(royaltyBps) || Number(royaltyBps) > 2500 || !/^[a-fA-F0-9]{64}$/.test(metadataHash)) throw new Error("Enter 0–2500 royalty basis points and a 32-byte metadata hash.");
    const values = { policyId: p, royaltyBps: BigInt(royaltyBps).toString(), metadataHash: metadataHash.toLowerCase() };
    if (action === "update") return { action, ...values };
    const ref = /^([a-fA-F0-9]{64})#([0-9]+)$/.exec(predecessor.trim());
    if (!ref || Number(ref[2]) > 65535) throw new Error("Enter the live sorted predecessor as transactionHash#outputIndex.");
    return { action, ...values, predecessor: { txHash: ref[1]!.toLowerCase(), index: Number(ref[2]) } };
  }
  async function prepare(event: React.FormEvent) {
    event.preventDefault();
    if (pending.current || outcomePending || networkError) return;
    if (!session.isConnected || !session.address) { session.openConnect({ chain: "cardano" }); return; }
    pending.current = true; setBusy(true); setError(null); setPrepared(null); setSubmitted(null);
    try {
      const identity = loyaltyKey(session);
      const op = operation();
      if (op.action !== "initialize") await ensureFreshHolderDiscovery(session);
      if (!active.current) return;
      const wallet = loyaltyWallet(session);
      const feeQuote = op.action === "initialize" ? undefined : await publicAPI.loyaltyQuote({ body: { wallet: loyaltyWallet(session), sessionToken: loyaltyToken(session), operation: op } });
      if (!active.current) return;
      const built = await (await import("@/lib/browser-tx")).buildBrowserRegistryTransaction({ operation: op, ...wallet, feeQuote });
      if (!active.current) return;
      const request: Request = { feeQuoteId: feeQuote?.id, operation: op, wallet, cbor: built.cbor, bodyHash: built.hash };
      const validation = await publicAPI.validateRegistry({ body: request });
      if (!active.current) return;
      if (validation.bodyHash !== built.hash || !validation.requiredKeys.length || validation.confirmation.serviceLovelace !== (feeQuote?.serviceLovelace ?? "0")) throw new Error("Registry validation differs from the reviewed browser transaction.");
      setPrepared({ identity, request, validation, feeQuote });
    } catch (error) { if (active.current) setError(error instanceof Error ? error.message : "Registry transaction could not be built."); }
    finally { if (active.current) { pending.current = false; setBusy(false); } }
  }
  async function sign() {
    if (!prepared || pending.current || networkError) return;
    if (session.address !== prepared.request.wallet.changeAddress) { setPrepared(null); setError("The wallet changed. Rebuild before signing."); return; }
    if (!outcomePending && prepared.feeQuote && Date.parse(prepared.feeQuote.expiresAt) <= Date.now()) { setPrepared(null); setError("Your service fee quote expired. Build again and review the new fee."); return; }
    pending.current = true; setBusy(true); setError(null);
    try {
      if (outcomePending) {
        const entry = pendingTransaction(session.address);
        if (!entry) throw new Error("Recovery record is unavailable. Check the transaction hash before another signature.");
        if (!await pendingConfirmed(entry) || !active.current) return;
        setOutcomePending(false);
        if (entry.kind !== "registry" || entry.hash !== prepared.request.bodyHash) {
          setPrepared(null);
          throw new Error("Previous transaction confirmed. Rebuild and review this operation.");
        }
        refreshWalletBenefits(session);
        setSubmitted(entry.hash); setPrepared(null);
        return;
      }
      // Revalidate freshly immediately before CIP-30; stale predecessors expire.
      const validation = await publicAPI.validateRegistry({ body: prepared.request });
      if (!active.current) return;
      if (validation.bodyHash !== prepared.validation.bodyHash || JSON.stringify(validation.confirmation) !== JSON.stringify(prepared.validation.confirmation)) throw new Error("Registry inputs changed. Rebuild and review again.");
      // signPayload is for CMS proofs; registry spends use the wallet transaction API.
      const result = await session.submitRegistry(prepared.request, prepared.validation.confirmation.serviceLovelace);
      if (!active.current) return;
      if (result.pending) {setOutcomePending(true);setSubmitted(result.txHash);return;}
      if (result.txHash !== prepared.validation.bodyHash) throw new Error("Submitted registry transaction hash changed.");
      setOutcomePending(false);
      setSubmitted(result.txHash); setPrepared(null);
    } catch (error) {
      if (!active.current) return;
      if (error instanceof ExpiredSubmissionError) { setOutcomePending(false); setPrepared(null); setSubmitted(null); }
      setError(error instanceof Error ? error.message : "Registry transaction was rejected.");
    }
    finally { if (active.current) { pending.current = false; setBusy(false); } }
  }
  async function retrySigned() {
    if (pending.current || !session.address) return;
    pending.current = true; setBusy(true); setError(null);
    try {
      const entry = pendingTransaction(session.address);
      if (!entry) throw new Error("Recovery record is unavailable. Check the transaction hash before another signature.");
      await retryPending(entry);
    } catch (cause) { if (active.current) setError(cause instanceof Error ? cause.message : "Signed transaction retry failed."); }
    finally { if (active.current) { pending.current = false; setBusy(false); } }
  }

  return <section className="mx-auto max-w-3xl space-y-4">
    <PageIntro title="Registry operator">Initialize the frozen release, publish a collection, or update its on-chain ownership and royalties.</PageIntro>
    <p className="flex items-start gap-2 glass p-3 sm:p-4 text-sm text-muted"><ShieldCheck aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" />Build first, review the operation and fees, then approve in your wallet.</p>
    <form aria-label="Registry operation" onSubmit={prepare} className="glass space-y-4 p-3 sm:p-4">
      <label className="block text-sm">Operation<select value={action} disabled={busy || outcomePending} onChange={e => { setAction(e.target.value as Operation["action"]); setPrepared(null); }} className="mt-1 w-full min-h-11 rounded-xl border border-border bg-background px-3 py-2">{["initialize", "publish", "update", "transfer", "claim"].map(name => <option key={name} value={name}>{name}</option>)}</select></label>
      {action !== "initialize" ? <RegistryField label="Collection policy" value={policyId} onChange={value => { setPolicy(value); setPrepared(null); }} busy={busy || outcomePending} /> : null}
      {action === "publish" || action === "update" ? <><RegistryField label="Royalty basis points" value={royaltyBps} onChange={value => { setRoyalty(value); setPrepared(null); }} busy={busy || outcomePending} /><RegistryField label="Metadata hash (32 bytes)" value={metadataHash} onChange={value => { setMetadata(value); setPrepared(null); }} busy={busy || outcomePending} /></> : null}
      {action === "publish" ? <RegistryField label="Live predecessor outref" value={predecessor} onChange={value => { setPredecessor(value); setPrepared(null); }} busy={busy || outcomePending} /> : null}
      {action === "transfer" || action === "claim" ? <RegistryField label="New owner payment address" value={owner} onChange={value => { setOwner(value); setPrepared(null); }} busy={busy || outcomePending} /> : null}
      <Button variant="primary" disabled={busy || outcomePending || Boolean(networkError)} className="max-w-full whitespace-normal px-4 py-2" type="submit">{busy ? "Working…" : "Build unsigned transaction"}</Button>
    </form>
    {networkError || error ? <p className="text-sm text-danger" role="alert">{networkError ?? error}</p> : null}
    {error && /holder|holdings|discovery/i.test(error) ? <><Button type="button" className="max-w-full whitespace-normal px-3 py-2 text-sm" onClick={() => { refreshWalletBenefits(session); setError(null); }}>Retry holder discovery</Button><Button type="button" className="max-w-full whitespace-normal px-3 py-2 text-sm" onClick={() => { skipHolderBenefits(session); setPrepared(null); setError(null); }}>Continue at loyalty fee without holder benefit</Button></> : null}
    {prepared ? <div className="glass space-y-3 p-3 sm:p-4">
      <h2 className="font-semibold">Review {prepared.request.operation.action}</h2>
      <pre className="overflow-auto whitespace-pre-wrap break-all text-xs">{JSON.stringify(prepared.request.operation, null, 2)}</pre>
      <p className="break-all text-sm">Body hash: {prepared.validation.bodyHash}</p>
      <p className="text-sm">Service fee: {Number(prepared.validation.confirmation.serviceLovelace) / 1_000_000} ADA. Ledger deposits and network fees are also paid by your wallet.</p>
      {prepared.feeQuote ? <p className="text-sm text-muted">Current fee tier: {prepared.feeQuote.tier}. {prepared.feeQuote.holderCategories?.length ? `Holder benefits applied: ${prepared.feeQuote.holderCategories.join(", ")}. ` : ""}Quote expires {new Date(prepared.feeQuote.expiresAt).toLocaleTimeString()}; build again to refresh and review the fee.</p> : null}
      <details><summary className="cursor-pointer text-sm">Unsigned CBOR</summary><pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all text-xs">{prepared.request.cbor}</pre></details>
      <Button variant="primary" disabled={busy || Boolean(networkError)} onClick={() => void sign()} type="button" className="max-w-full whitespace-normal px-4 py-2">{outcomePending ? "Check transaction status" : "Review in wallet and submit"}</Button>
    </div> : null}
    {outcomePending ? <Button type="button" className="max-w-full whitespace-normal px-4 py-2" disabled={busy} onClick={() => void retrySigned()}>Retry previous signed transaction</Button> : null}
    {submitted ? <p role="status" className="break-all text-sm text-up">{outcomePending ? "Pending" : "Submitted"}: {submitted}. {outcomePending ? "Check status again without another signature." : "Wait for ledger confirmation before continuing."}</p> : null}
  </section>;
}

function RegistryField({ label, value, onChange, busy }: { label: string; value: string; onChange: (value: string) => void; busy: boolean }) {
  return <label className="block text-sm">{label}<input required value={value} disabled={busy} onChange={e => onChange(e.target.value)} className="mt-1 w-full min-h-11 rounded-xl border border-border bg-background px-3 py-2 font-mono text-sm" /></label>;
}

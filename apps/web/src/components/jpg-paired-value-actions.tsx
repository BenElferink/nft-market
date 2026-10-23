"use client";
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import type { Listing, MarketPaymentSelection as Selection, Offer, TxIntent } from "@aggro/types";
import { isValueOffer, jpgPairedValueIntent, loadJpgPairedListing, marketOrderFundingStatus, valueOfferSellerAmount } from "@aggro/tx";
import { makePublicChainClient } from "@aggro/tx/public-provider";
import { publicAPI } from "@/lib/public-api";
import { controlsPayment, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError } from "@/lib/listing-access";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { useMarketOrderWallet } from "@/lib/use-market-order-wallet";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import { MarketPaymentSelection } from "./market-payment-selection";
import { NativeAssets } from "./native-assets";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { useWalletSession } from "./wallet-session";
import { useTradingUnavailable } from "./trading-status";

export function JpgPairedValueActions({offer,target}:{offer:Offer;target?:Listing}){
 const session=useWalletSession(),scope=JSON.stringify([walletSessionKey(session),offer,target]);
 return <ScopedJpgPair key={scope} offer={offer} target={target}/>;
}
function ScopedJpgPair({offer,target}:{offer:Offer;target?:Listing}){
 const session=useWalletSession(),networkError=connectedNetworkError(session),tradingError=useTradingUnavailable(),balances=useMarketOrderWallet(JSON.stringify([offer,target]));
 const [source,setSource]=useState<Listing|null>(null),[busy,setBusy]=useState(false),[sourceError,setError]=useState<string|null>(null),[selected,setSelected]=useState<Selection[]>([]),[enabled,setEnabled]=useState(false),[review,setReview]=useState<{intent:TxIntent;scope:string}|null>(null);
 const alive=useRef(false),generation=useRef(0);useLayoutEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);
 const connected=session.isConnected&&session.connectedChain==="cardano"&&Boolean(session.address)&&!networkError;
 const eligible=target?.venue==="jpg-v2"&&target.marketProfile==="jpg-v2-swap"&&controlsPayment(sessionIdentity(session),target.seller)&&!controlsPayment(sessionIdentity(session),offer.offeror);
 const value=useMemo(()=>{if(!balances.value||!source?.marketOrder)return null;const units=new Map<string,bigint>();for(const a of [...balances.value.assets,...source.marketOrder.source.value.assets??[]])if(!isAggroFeeReceiptUnit(a.unit))units.set(a.unit,(units.get(a.unit)??0n)+BigInt(a.quantity));return {lovelace:balances.value.lovelace,assets:[...units].sort(([a],[b])=>a.localeCompare(b)).map(([unit,q])=>({unit,quantity:q.toString()}))};},[balances.value,source]);
 const held=useMemo(()=>new Set(value?.assets.map(a=>a.unit)??[]),[value]);
 const funding=offer.marketOrder&&value?marketOrderFundingStatus(offer.marketOrder,selected,value):{ready:false,error:"Refresh this source and ordinary wallet quantities."};
 const forbidden=offer.marketOrder?.obligations.some(p=>p.exact.assets?.some(a=>isAggroFeeReceiptUnit(a.unit)));
 const canReview=connected&&eligible&&enabled&&source&&funding.ready&&!forbidden&&!balances.busy&&!busy&&!tradingError;
 const refresh=async()=>{if(!target||!connected||!eligible)return;const sequence=++generation.current;setSource(null);setSelected([]);setEnabled(false);setReview(null);setError(null);setBusy(true);try{await Promise.all([balances.refresh(),loadJpgPairedListing(makePublicChainClient(publicAPI,"mainnet"),target).then(fresh=>{if(alive.current&&sequence===generation.current)setSource(fresh);})]);}catch(cause){if(alive.current&&sequence===generation.current)setError(cause instanceof Error?cause.message:"Listed source could not be refreshed.");}finally{if(alive.current&&sequence===generation.current)setBusy(false);}};
 if(!isValueOffer(offer)||!target||target.venue!=="jpg-v2"||target.marketProfile!=="jpg-v2-swap")return null;
 const open=()=>{if(!canReview||!session.address||!source)return;try{setReview({intent:jpgPairedValueIntent(offer,source,session.address,selected,session.addresses),scope:balances.scope});}catch(cause){setError(cause instanceof Error?cause.message:"Paired source review unavailable.");}};
 const intent=review?.scope===balances.scope?review.intent:null;
 let proceeds="";try{proceeds=valueOfferSellerAmount(offer);}catch{/* The complete source error below remains visible. */}
 return <section className="min-w-0 basis-full space-y-3 rounded-md border border-border p-3" aria-label="Listed JPG source for existing offer">
  <p className="text-xs font-medium">Listed source plus ordinary wallet supplements · {proceeds} lovelace residual proceeds</p>
  <p className="break-all text-xs">Original source {target.utxo.txHash}#{target.utxo.index}</p>
  {source?.marketOrder?<><NativeAssets assets={source.marketOrder.source.value.assets??[]} label="Complete original source native assets"/><p className="text-xs">All {source.marketOrder.source.value.lovelace} original source lovelace and every unselected native quantity return to its owner.</p></>:null}
  <ol aria-label="Paired ordered requested assets" className="min-w-0 space-y-2">{offer.marketOrder?.obligations.map(p=><li key={p.payoutIndex} className="min-w-0 space-y-1"><p className="break-all text-xs">Recipient {p.payoutIndex+1}: {p.address} · {p.exact.lovelace} lovelace from offer escrow</p><NativeAssets assets={p.exact.assets??[]} label={`Paired exact recipient ${p.payoutIndex+1}`}/>{p.wildcards?.map(w=><p className="break-all text-xs" key={w.policyId}>Plus {w.quantity} raw units under policy {w.policyId}</p>)}</li>)}</ol>
  {value&&offer.marketOrder?<MarketPaymentSelection order={offer.marketOrder} held={held} value={selected} onChange={next=>{setSelected(next);setReview(null);}}/>:null}
  <label className="flex items-start gap-2 text-xs"><input type="checkbox" checked={enabled} disabled={!source||!eligible||!connected} onChange={event=>{setEnabled(event.target.checked);setReview(null);}}/>Use this listed source and ordinary wallet supplements</label>
  <p className="text-xs text-muted">The owner withdraws this source. Its original sale obligations are waived by the required owner signature. Current output minimums and network fees remain separate; no Aggro service fee applies.</p>
  <div className="flex flex-wrap gap-2">{connected?<button type="button" className="btn-ghost px-3 py-2 text-xs" disabled={!eligible||busy||balances.busy} aria-busy={busy||balances.busy} onClick={()=>void refresh()}>Refresh listed source and wallet</button>:<button type="button" className="btn-ghost px-3 py-2 text-xs" onClick={()=>session.openConnect({chain:"cardano"})}>Connect Cardano wallet</button>}<button type="button" className="btn-up px-3 py-2 text-xs" disabled={!canReview} onClick={open}>Review offer with listed source</button></div>
  <p aria-live="polite" className="break-words text-xs text-muted">{networkError??tradingError??sourceError??balances.error??(!eligible?"Select an original source controlled by this wallet.":forbidden?"Fee authorization receipts cannot fulfill this offer.":funding.error??"Review the complete source, supplemental raw quantities and refunds before signing.")}</p>
  <TxConfirmDrawer open={intent!==null} intent={intent} onClose={()=>setReview(null)} confirmLabel="Confirm paired source offer"/>
 </section>;
}

"use client";

import { useState } from "react";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { marketOrderCan } from "@aggro/types";
import { jpgOwnerCancelBatchIntent, unlistIntent } from "@aggro/tx";
import { controlsPayment, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError } from "@/lib/listing-access";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { orderSourceKey } from "@/lib/order-source";
import { useWalletSession } from "./wallet-session";
import { TxConfirmDrawer } from "./tx-confirm-drawer";

type SourceRow = { kind:"source"; listing:Listing } | { kind:"offer"; offer:Offer };
const order = (row:SourceRow) => row.kind==="source"?row.listing:row.offer;
export function JpgBatchCancelActions({listings,offers=[]}:{listings:readonly Listing[];offers?:readonly Offer[]}){
 const session=useWalletSession(),identity=sessionIdentity(session),owned=(o:Listing|Offer)=>o.marketProfile==="jpg-v2-swap"&&o.marketOrder?.profile==="jpg-v2-swap"&&marketOrderCan(o,"offeror"in o?"cancelOffer":"unlist")&&controlsPayment(identity,o.marketOrder.refundAddress);
 const candidates:SourceRow[]=[...listings.filter(owned).map(listing=>({kind:"source"as const,listing})),...offers.filter(owned).map(offer=>({kind:"offer"as const,offer}))],rows=[...new Map(candidates.map(row=>[orderSourceKey(order(row)),row])).values()];
 return <JpgCancelChoices key={JSON.stringify([walletSessionKey(session),rows])} rows={rows}/>;
}
function JpgCancelChoices({rows}:{rows:readonly SourceRow[]}){
 const session=useWalletSession(),[selection,setSelection]=useState<string[]>([]),[intent,setIntent]=useState<TxIntent|null>(null),[open,setOpen]=useState(false),[locked,setLocked]=useState(false),[spent,setSpent]=useState<string[]>([]),networkError=connectedNetworkError(session);
 if(rows.length<2)return null;
 const visible=rows.filter(row=>!spent.includes(orderSourceKey(order(row)))),selected=visible.filter(row=>selection.includes(orderSourceKey(order(row)))),sameOwner=selected.length===2&&order(selected[0]!).marketOrder!.makerAuthority===order(selected[1]!).marketOrder!.makerAuthority,ready=sameOwner&&!networkError;
 if(visible.length<2&&spent.length>0)return <p role="status" className="text-sm text-muted">Selected JPG sources were recovered.</p>;
 return <fieldset className="min-w-0 space-y-2 rounded-xl border border-border p-3" data-testid="jpg-batch-cancel">
  <legend className="px-1 text-sm font-medium">Recover two existing JPG sources</legend>
  <p className="text-xs text-muted">Choose two sources with the same controlling owner. Existing ADA offers keep their requested assets separate from owned source Value. Every original ADA and native unit returns separately; no price payment or Aggro service fee applies.</p>
  {visible.map(row=>{const source=order(row);return <label key={orderSourceKey(source)} className="flex min-w-0 items-start gap-2 text-xs"><input type="checkbox" disabled={locked} checked={selection.includes(orderSourceKey(source))} onChange={e=>{setIntent(null);setSelection(old=>e.target.checked?[...old,orderSourceKey(source)]:old.filter(k=>k!==orderSourceKey(source)));}}/><span className="min-w-0 break-all">{row.kind==="source"?row.listing.name:"Existing ADA offer"} · {source.utxo.txHash}#{source.utxo.index}</span></label>;})}
  <p role="status" className="text-xs text-muted">{networkError??(selected.length!==2?"Select exactly two original sources.":!sameOwner?"Both sources must have the same controlling owner.":"Two complete owner returns selected.")}</p>
  <button type="button" className="btn-ghost px-3 py-2 text-sm" disabled={!ready||locked} onClick={()=>{if(!ready)return;const offers=selected.flatMap(row=>row.kind==="offer"?[row.offer]:[]),listings=selected.flatMap(row=>row.kind==="source"?[row.listing]:[]);setIntent(offers.length?jpgOwnerCancelBatchIntent(offers,listings[0]?.marketOrder):unlistIntent(listings));setOpen(true);}}>Review two source recoveries</button>
  {locked ? <button type="button" className="btn-ghost px-3 py-2 text-sm" onClick={()=>setOpen(true)}>Resume pending source recovery</button> : null}
  <TxConfirmDrawer open={open&&intent!==null} intent={intent} onClose={()=>{setOpen(false);if(!locked)setIntent(null);}} onPending={setLocked} onConfirmed={()=>{setSpent(old=>[...old,...selection]);setSelection([]);setLocked(false);setIntent(null);setOpen(false);}} confirmLabel="Confirm two source recoveries"/>
 </fieldset>;
}

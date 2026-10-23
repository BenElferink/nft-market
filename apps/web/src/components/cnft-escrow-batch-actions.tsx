"use client";
import {useState} from "react";
import type {Offer,TxIntent} from "@aggro/types";
import {marketOrderCan} from "@aggro/types";
import {controlsPayment,sessionIdentity} from "@/lib/cardano-address";
import {connectedNetworkError} from "@/lib/listing-access";
import {walletSessionKey} from "@/lib/wallet-session-key";
import {orderSourceKey} from "@/lib/order-source";
import {useWalletSession} from "./wallet-session";
import {TxConfirmDrawer} from "./tx-confirm-drawer";

export function CnftEscrowBatchActions({offers}:{offers:Offer[]}){
 const session=useWalletSession(),identity=sessionIdentity(session),rows=[...new Map(offers.filter(o=>o.marketProfile==="cnft-v3-escrow"&&marketOrderCan(o,"cancelOffer")&&controlsPayment(identity,o.offeror)).map(o=>[orderSourceKey(o),o])).values()];
 return <EscrowChoices key={JSON.stringify([walletSessionKey(session),rows])} offers={rows}/>;
}
function EscrowChoices({offers}:{offers:Offer[]}){
 const session=useWalletSession(),[selected,setSelected]=useState<string[]>([]),[intent,setIntent]=useState<TxIntent|null>(null),networkError=connectedNetworkError(session);
 if(offers.length<2)return null;
 const rows=offers.filter(o=>selected.includes(orderSourceKey(o))),ready=rows.length>=2&&rows.length<=16&&!networkError;
 return <fieldset className="min-w-0 space-y-2 rounded-xl border border-border p-3" data-testid="cnft-escrow-batch">
  <legend className="px-1 text-sm font-medium">Cancel existing CNFT bids</legend>
  <p className="text-xs text-muted">Choose two to sixteen owned sources. Each complete source returns separately to its owner; authenticated bid witness tokens are burned together. No service fee applies.</p>
  {offers.map(o=><label key={orderSourceKey(o)} className="flex min-w-0 items-start gap-2 text-xs"><input type="checkbox" checked={selected.includes(orderSourceKey(o))} onChange={e=>{setIntent(null);setSelected(old=>e.target.checked?[...old,orderSourceKey(o)]:old.filter(k=>k!==orderSourceKey(o)));}}/><span className="break-all">{o.utxo.txHash}#{o.utxo.index}</span></label>)}
  <p role="status" className="text-xs text-muted">{networkError??(rows.length>16?"Choose at most sixteen sources.":`${rows.length} existing sources selected.`)}</p>
  <button type="button" className="btn-ghost px-3 py-2 text-sm" disabled={!ready} onClick={()=>{if(ready)setIntent({kind:"cancel-offer",chain:"cardano",venue:"cnftio",description:`Cancel ${rows.length} existing CNFT escrow sources`,aggroService:false,payouts:[],notes:[],build:{action:"cancel-offer",offer:rows[0]!,offers:rows}});}}>Review selected cancellations</button>
  <TxConfirmDrawer open={intent!==null} intent={intent} onClose={()=>setIntent(null)} confirmLabel="Confirm selected cancellations"/>
 </fieldset>;
}

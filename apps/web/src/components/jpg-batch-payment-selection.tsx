"use client";

import { useState } from "react";
import type { Listing, MarketPaymentSelection as PaymentSelection } from "@aggro/types";
import { jpgGeneralBatchFundingStatus, jpgGeneralBatchPaymentRows } from "@aggro/tx";
import { useMarketOrderWallet } from "@/lib/use-market-order-wallet";
import { connectedNetworkError } from "@/lib/listing-access";
import { useWalletSession } from "./wallet-session";
import { MarketPaymentSelection } from "./market-payment-selection";

/** Choices are scoped to the exact ordered sources and a fresh wallet snapshot.
 * The flattened row view labels a selection; each original order stays separate. */
export function useJpgBatchPaymentSelection(listings:readonly Listing[],enabled:boolean){
 const session=useWalletSession(),qualifies=listings.length>0&&listings.length<=2&&listings.every(l=>l.marketProfile==="jpg-v2-swap"&&l.marketOrder?.profile==="jpg-v2-swap"),orders=qualifies?listings.map(l=>l.marketOrder!):[];
 const native=orders.some(m=>m.obligations.some(p=>p.exact.assets?.length||p.wildcards?.length));
 const balances=useMarketOrderWallet(JSON.stringify([enabled,orders.map(m=>[m.orderId,m.source,m.obligations])])),[choices,setChoices]=useState<{scope:string;rows:PaymentSelection[]}>({scope:"",rows:[]});
 const selected=choices.scope===balances.scope?choices.rows:[],status=!native?{ready:true}:balances.value?jpgGeneralBatchFundingStatus(orders,selected,balances.value):{ready:false,error:"Refresh wallet quantities to review both sources' complete payments."};
 const held=new Set(balances.value?.assets.map(a=>a.unit)??[]),view=orders[0]?{...orders[0],obligations:jpgGeneralBatchPaymentRows(orders)}:null;
 const control=native&&view?<div className="min-w-0 space-y-3" data-testid="jpg-batch-payment-choices">
  <p className="text-sm">Each source keeps its own original price. Named payments and selected policy quantities from every source add together.</p>
  {orders.map((m,i)=><p key={m.orderId} className="break-all text-xs text-muted">Source {i+1}: {m.source.ref.txHash}#{m.source.ref.index} · {m.obligations.length} ordered recipient rows</p>)}
  <button type="button" className="btn-ghost px-3 py-2 text-xs" disabled={balances.busy||!session.isConnected||Boolean(connectedNetworkError(session))} onClick={()=>void balances.refresh()}>{balances.busy?"Refreshing wallet quantities…":"Refresh batch wallet quantities"}</button>
  {balances.value?<MarketPaymentSelection order={view} held={held} value={selected} onChange={rows=>setChoices({scope:balances.scope,rows})}/>:null}
  <p role="status" className="break-words text-xs text-muted">{balances.error??(status.ready?"The wallet holds both sources' named and additional wildcard quantities.":status.error)}</p>
 </div>:null;
 return{ready:status.ready,selections:selected,control,error:status.ready?undefined:status.error};
}

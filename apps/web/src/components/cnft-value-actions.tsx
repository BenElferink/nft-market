"use client";
import { useState } from "react";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { marketOrderCan } from "@aggro/types";
import { formatAda, marketOrderFundingStatus } from "@aggro/tx";
import { controlsPayment, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError } from "@/lib/listing-access";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { useMarketOrderWallet } from "@/lib/use-market-order-wallet";
import { NativeAssets } from "./native-assets";
import { CnftReceiveSelection, cnftReceiveSelectionReady } from "./cnft-receive-selection";
import { CnftActivityRedemptionActions } from "./cnft-activity-redemption-actions";
import { CnftDirectCloseActions } from "./cnft-direct-close-actions";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { useWalletSession } from "./wallet-session";
import { useTradingUnavailable } from "./trading-status";

export function isCnftValueOrder(order: Listing | Offer): boolean {
  return !!order.marketOrder && ["cnft-v1","cnft-v2","cnft-v3-direct","cnft-v3-exchanger"].includes(order.marketProfile??"");
}
export function CnftValueActions({ order }: {order:Listing|Offer}) {
  const session=useWalletSession(),scope=JSON.stringify([walletSessionKey(session),order.utxo,order.marketOrder]);
  if ("offeror" in order && order.marketProfile === "cnft-v3-exchanger" && order.marketOrder) return <CnftActivityRedemptionActions key={scope} offer={order}/>;
  return <ScopedCnftValueActions key={scope} order={order}/>;
}
function ScopedCnftValueActions({order}:{order:Listing|Offer}) {
  const session=useWalletSession(),networkError=connectedNetworkError(session),tradingError=useTradingUnavailable(),manifest=order.marketOrder;
  const balances=useMarketOrderWallet(JSON.stringify([order.utxo,manifest]));
  const [selected,setSelected]=useState<{unit:string;quantity:string}[]>([]),[intent,setIntent]=useState<TxIntent|null>(null);
  const offer="offeror" in order,owner=controlsPayment(sessionIdentity(session),offer?order.offeror:order.seller),connected=session.isConnected&&session.connectedChain==="cardano"&&!!session.address&&!networkError;
  if(!manifest||!isCnftValueOrder(order))return null;
  const funding=balances.value?marketOrderFundingStatus(manifest,[],balances.value):{ready:false,error:"Refresh wallet quantities before reviewing."};
  const ready=cnftReceiveSelectionReady(manifest,selected,offer),canTrade=connected&&!owner&&!order.recoveryOnly&&ready&&funding.ready&&!balances.busy&&!tradingError&&marketOrderCan(order,offer?"acceptOffer":"buy");
  const canCancel=connected&&owner&&!balances.busy&&!tradingError&&marketOrderCan(order,offer?"cancelOffer":"unlist");
  const change=(next:typeof selected)=>{setSelected(next);setIntent(null);};
  const refresh=async()=>{setSelected([]);setIntent(null);await balances.refresh();};
  function review(cancel:boolean){
    if(cancel?!canCancel:!canTrade)return;
    const build=offer?cancel?{action:"cancel-offer" as const,offer:order}:{action:"accept-offer" as const,offer:order,selectedReceives:selected}:{action:cancel?"unlist" as const:"buy" as const,listings:[order],...cancel?{}:{selectedReceives:selected}};
    setIntent({kind:build.action,chain:"cardano",venue:"cnftio",aggroService:!offer&&!cancel,description:cancel?"Recover the complete existing CNFT source":"Settle this CNFT order with explicit raw source quantities",notes:[],payouts:[],build});
  }
  return <section className="min-w-0 basis-full space-y-3" data-testid="cnft-value-actions" aria-label="Existing CNFT Value order">
    <CnftDirectCloseActions order={order}/>
    <p className="text-sm font-medium">Complete source and fixed recipient obligations</p>
    <ol className="min-w-0 space-y-2" aria-label="Ordered fixed CNFT obligations">{manifest.obligations.map(row=><li className="min-w-0 space-y-1 rounded-lg border border-border p-3" key={row.payoutIndex}><p className="break-all text-xs">Recipient {row.payoutIndex+1}: {row.address}</p>{row.exact.lovelace!=="0"?<p className="text-xs tabular">{formatAda(row.exact.lovelace,"cardano")} ADA {offer?"from offer escrow":"consideration"}</p>:null}<NativeAssets assets={row.exact.assets??[]} label={`Fixed assets for recipient ${row.payoutIndex+1}`}/></li>)}</ol>
    {!owner&&!order.recoveryOnly?<CnftReceiveSelection order={manifest} value={selected} onChange={change} disabled={balances.busy}/>:null}
    {offer&&!owner?<p className="text-xs text-muted">Leave every native source asset unselected for ADA-only proceeds. The remaining source assets return to the maker. Every requested native quantity is funded separately by your wallet. No Aggro service fee applies.</p>:null}
    <div className="flex flex-wrap gap-2">{connected?<button className="btn-ghost px-3 py-2 text-sm" type="button" disabled={balances.busy} onClick={()=>void refresh()}>{balances.busy?"Refreshing wallet quantities…":"Refresh wallet quantities"}</button>:<button className="btn-ghost px-3 py-2 text-sm" type="button" onClick={()=>session.openConnect({chain:"cardano"})}>Connect Cardano wallet</button>}
      {owner?<button type="button" className="btn-down px-3 py-2 text-sm" disabled={!canCancel} onClick={()=>review(true)}>Review complete recovery</button>:<button type="button" className="btn-up px-3 py-2 text-sm" disabled={!canTrade} onClick={()=>review(false)}>{offer?"Review selected offer proceeds":"Review selected purchase"}</button>}
    </div>
    <p role="status" className="break-words text-xs text-muted">{networkError??tradingError??balances.error??(!owner&&!ready?"Choose a valid nonempty source selection for a purchase.":!owner&&!funding.ready?funding.error:owner?"Recovery returns the complete original source. A new listing uses Aggro.":"Review the source partition, every recipient and output funding before signing.")}</p>
    <TxConfirmDrawer open={intent!==null} intent={intent} onClose={()=>setIntent(null)} confirmLabel={owner?"Confirm complete recovery":offer?"Confirm existing offer":"Confirm selected purchase"}/>
  </section>;
}

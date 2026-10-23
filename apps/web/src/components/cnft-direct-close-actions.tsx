"use client";

import { useState } from "react";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { marketOrderCan } from "@aggro/types";
import { formatAda } from "@aggro/tx";
import { paymentCredentialHex, paymentCredentialIsScript, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError } from "@/lib/listing-access";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { NativeAssets } from "./native-assets";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { useTradingUnavailable } from "./trading-status";
import { useWalletSession } from "./wallet-session";

export function CnftDirectCloseActions({order}:{order:Listing|Offer}){
 const session=useWalletSession();
 return <ScopedCloseActions key={JSON.stringify([walletSessionKey(session),order.utxo,order.cnftClose,order.marketOrder])} order={order}/>;
}
function ScopedCloseActions({order}:{order:Listing|Offer}){
 const session=useWalletSession(),networkError=connectedNetworkError(session),tradingError=useTradingUnavailable();
 const[intent,setIntent]=useState<TxIntent|null>(null),[spent,setSpent]=useState(false);
 const state=order.cnftClose,manifest=order.marketOrder;
 if(order.marketProfile!=="cnft-v3-direct"||!state||!manifest)return null;
 const offer="offeror" in order,connected=session.isConnected&&session.connectedChain==="cardano"&&!!session.address&&!networkError;
 const validTimeout=state.timeout===undefined||/^(0|[1-9][0-9]{0,19})$/.test(state.timeout)&&BigInt(state.timeout)<=0xffffffffffffffffn;
 const ready=connected&&!spent&&!tradingError&&validTimeout&&marketOrderCan(order,offer?"cancelOffer":"unlist");
 const emergency=!!state.emergencyKey&&sessionIdentity(session).addresses.some(a=>!paymentCredentialIsScript(a)&&paymentCredentialHex(a)===state.emergencyKey);
 const timeout=state.timeout===undefined||!validTimeout?undefined:BigInt(state.timeout),date=timeout!==undefined&&timeout<=8640000000000000n?new Date(Number(timeout)).toISOString():undefined;
 function review(action:"close"|"emergency-close"){
  if(!ready||action==="emergency-close"&&!emergency)return;
  const build=offer?{action:"cancel-offer" as const,offer:order,cnftAction:action}:{action:"unlist" as const,listings:[order],cnftAction:action};
  setIntent({kind:build.action,chain:"cardano",venue:"cnftio",aggroService:false,description:action==="close"?"Recover an expired CNFT source for its original owner":"Recover a CNFT source with its configured emergency key",notes:[],payouts:[],build});
 }
 return <section className="min-w-0 space-y-3 rounded-lg border border-border p-3" aria-label="Configured CNFT recovery" data-testid="cnft-direct-close-actions">
  <p className="text-sm font-medium">Configured recovery to the original owner</p>
  <p className="break-all text-xs text-muted">Original owner: {manifest.refundAddress}</p>
  <p className="text-xs">The complete source returns to its original owner, including {formatAda(manifest.source.value.lovelace,"cardano")} ADA and every original native asset. Your wallet funds the network fee and any output minimum increase. No service fee applies.</p>
  <NativeAssets assets={manifest.source.value.assets??[]} label="Complete owner recovery assets"/>
  <details className="min-w-0 text-xs"><summary className="cursor-pointer">Original minimum return configured by the source</summary><p className="mt-2">{formatAda(state.requiredValue.lovelace,"cardano")} ADA</p><NativeAssets assets={state.requiredValue.assets??[]} label="Configured minimum return assets"/></details>
  {state.timeout!==undefined?<p className="break-words text-xs text-muted">Configured timeout: {date??`${state.timeout} POSIX milliseconds`}. The current chain clock and validity interval are checked during review.</p>:null}
  <div className="flex flex-wrap gap-2">{!connected?<button type="button" className="btn-ghost px-3 py-2 text-sm" onClick={()=>session.openConnect({chain:"cardano"})}>Connect Cardano wallet</button>:null}
   {state.timeout!==undefined?<button type="button" className="btn-ghost px-3 py-2 text-sm" disabled={!ready} onClick={()=>review("close")}>Review timed recovery</button>:null}
   {emergency?<button type="button" className="btn-ghost px-3 py-2 text-sm" disabled={!ready} onClick={()=>review("emergency-close")}>Review emergency recovery</button>:null}
  </div>
  {spent?<p role="status" className="text-xs">This source was recovered. Refresh to view current orders.</p>:!validTimeout?<p role="alert" className="text-xs">The configured deadline is malformed. Refresh this source.</p>:networkError||tradingError?<p role="status" className="break-words text-xs text-muted">{networkError??tradingError}</p>:null}
  <TxConfirmDrawer open={intent!==null} intent={intent} onClose={()=>setIntent(null)} onConfirmed={()=>{setSpent(true);setIntent(null);}} confirmLabel="Confirm recovery to original owner"/>
 </section>;
}

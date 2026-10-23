"use client";

import {useEffect,useRef,useState} from "react";
import {marketProfileCan,type CNFTExchangeCounter,type Offer,type TxIntent} from "@aggro/types";
import {formatAda} from "@aggro/tx";
import {connectedNetworkError} from "@/lib/listing-access";
import {orderSourceKey} from "@/lib/order-source";
import {publicAPI} from "@/lib/public-api";
import {walletSessionKey} from "@/lib/wallet-session-key";
import {NativeAssets} from "./native-assets";
import {TxConfirmDrawer} from "./tx-confirm-drawer";
import {useTradingUnavailable} from "./trading-status";
import {useWalletSession} from "./wallet-session";

export function CnftActivityRedemptionActions({offer}:{offer?:Offer}){
 const session=useWalletSession();
 return !offer||offer.marketProfile==="cnft-v3-exchanger"?<RedemptionChoices key={JSON.stringify([walletSessionKey(session),offer?.utxo,offer?.marketOrder])} offer={offer}/>:null;
}
function RedemptionChoices({offer}:{offer?:Offer}){
 const session=useWalletSession(),networkError=connectedNetworkError(session),tradingError=useTradingUnavailable();
 const[escrows,setEscrows]=useState<Offer[]>([]),[counter,setCounter]=useState<CNFTExchangeCounter|null>(null),[cursor,setCursor]=useState<string|undefined>(),[selected,setSelected]=useState<string[]>([]),[loaded,setLoaded]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState<string|null>(null),[intent,setIntent]=useState<TxIntent|null>(null),[spent,setSpent]=useState(false);
 const request=useRef<AbortController|null>(null);
 useEffect(()=>()=>request.current?.abort(),[]);
 const connected=session.isConnected&&session.connectedChain==="cardano"&&session.networkId===1&&!!session.address&&!networkError;
 const ready=connected&&!tradingError&&!spent&&marketProfileCan("cnft-v3-exchanger","cancelOffer");
 const rows=escrows.filter(o=>selected.includes(orderSourceKey(o)));
 async function load(next?:string){
  request.current?.abort();const controller=new AbortController();request.current=controller;
  setBusy(true);setError(null);setIntent(null);
  try{
   const options={query:next?{cursor:next}:{},signal:controller.signal};
   const page=offer?await publicAPI.activityEscrows({...options,path:{id:offer.id}}):await publicAPI.marketActivityEscrows(options);
   if(controller.signal.aborted)return;
   if(page.hasMore&&(!page.nextCursor||page.nextCursor===next))throw new Error("The next activity escrow page is unavailable. Reload current sources.");
   if(!page.counter)throw new Error("The authenticated activity counter is unavailable.");
   if(!/^[1-9][0-9]{0,19}$/.test(page.counter.rewardRate)||BigInt(page.counter.rewardRate)>0xffffffffffffffffn||!/^([a-f0-9]{2}){28,60}$/.test(page.counter.activityUnit)||!/^([a-f0-9]{2}){28,60}$/.test(page.counter.rewardUnit))throw new Error("The activity counter reward terms are malformed.");
   const quantity=(v:string)=>/^[1-9][0-9]{0,19}$/.test(v)&&BigInt(v)<=0xffffffffffffffffn;
   if(page.escrows.some(o=>o.venue!=="cnftio"||o.marketProfile!=="cnft-v3-exchanger"||!o.marketOrder||!quantity(o.marketOrder.source.value.lovelace)||o.marketOrder.source.value.assets?.some(a=>!/^([a-f0-9]{2}){28,60}$/.test(a.unit)||!quantity(a.quantity))))throw new Error("Activity escrow identities or raw quantities changed. Reload current sources.");
   if(next&&counter&&JSON.stringify(counter)!==JSON.stringify(page.counter))throw new Error("The activity counter changed between pages. Reload current sources.");
   setEscrows(old=>[...new Map([...(next?old:[]),...page.escrows].map(o=>[orderSourceKey(o),o])).values()]);
   setCounter(page.counter);if(!next)setSelected([]);
   setCursor(page.hasMore?page.nextCursor:undefined);setLoaded(true);
  }catch(cause){if(!controller.signal.aborted){setError(cause instanceof Error?cause.message:"Current activity escrows could not be loaded.");setSelected([]);setCounter(null);}}
  finally{if(!controller.signal.aborted)setBusy(false);}
 }
 function review(){if(!ready||busy||!counter||rows.length<1||rows.length>32)return;setIntent({kind:"redeem-activity",chain:"cardano",venue:"cnftio",aggroService:false,description:`Redeem activity from ${rows.length} existing CNFT escrows for their original owners`,notes:[],payouts:[],build:{action:"redeem-activity",escrows:rows,exchangeCounter:counter}});}
 return <section className="min-w-0 space-y-3 rounded-lg border border-border p-3" aria-label="Existing CNFT activity redemption" data-testid="cnft-activity-redemption">
  <p className="text-sm font-medium">Redeem existing activity for its owners</p>
  <p className="text-xs text-muted">Anyone may fund this redemption. Rewards and complete source remainders return to their original owners. Your wallet pays network fees and any output minimum increase. No service fee applies.</p>
  {!connected?<button type="button" className="btn-ghost px-3 py-2 text-sm" onClick={()=>session.openConnect({chain:"cardano"})}>Connect Cardano wallet</button>:null}
  <button type="button" className="btn-ghost px-3 py-2 text-sm" disabled={busy||spent||!!tradingError} onClick={()=>void load()}>{loaded?"Reload activity escrows":"Load activity escrows"}</button>
  {busy?<p role="status" className="text-xs">Checking current activity escrows and counter…</p>:null}
  {error?<p role="alert" className="break-words text-xs">{error}</p>:null}
  {networkError||tradingError?<p role="status" className="break-words text-xs text-muted">{networkError??tradingError}</p>:null}
  {loaded&&!escrows.length&&!busy?<p className="text-xs text-muted">No qualified activity escrows on the loaded page.</p>:null}
  {counter?<p className="break-all text-xs text-muted">Counter source: {counter.source.ref.txHash}#{counter.source.ref.index}. Current count: {counter.count}. Reward rate: {counter.rewardRate} raw reward units per activity unit. Preparation binds the selected burn, owner rewards and exact continuing counter.</p>:null}
  {escrows.length?<fieldset className="min-w-0 space-y-2"><legend className="text-sm font-medium">Select one to 32 existing activity sources</legend>{escrows.map(o=>{
   const manifest=o.marketOrder!,value=manifest.source.value,burn=counter?value.assets?.find(a=>a.unit===counter.activityUnit):undefined;
   return <label key={orderSourceKey(o)} className="flex min-w-0 items-start gap-2 rounded-lg border border-border p-3 text-xs"><input type="checkbox" className="mt-1 shrink-0" checked={selected.includes(orderSourceKey(o))} disabled={busy||spent||!counter||!selected.includes(orderSourceKey(o))&&selected.length>=32} onChange={e=>{setIntent(null);setSelected(old=>e.target.checked?[...old,orderSourceKey(o)]:old.filter(k=>k!==orderSourceKey(o)));}}/><span className="min-w-0 space-y-1"><span className="block break-all">Source: {o.utxo.txHash}#{o.utxo.index}</span><span className="block break-all">Original owner: {manifest.refundAddress}</span><span className="block">Owner ADA return: {formatAda(value.lovelace,"cardano")} ADA</span><NativeAssets assets={(value.assets??[]).filter(a=>a.unit!==counter?.activityUnit)} label="Complete native owner remainder"/>{burn?<NativeAssets assets={[burn]} label="Activity to burn for this owner"/>:null}{burn&&counter?<NativeAssets assets={[{unit:counter.rewardUnit,quantity:(BigInt(burn.quantity)*BigInt(counter.rewardRate)).toString()}]} label="Raw reward for this owner"/>:null}</span></label>;
  })}</fieldset>:null}
  {cursor?<button type="button" className="btn-ghost px-3 py-2 text-sm" disabled={busy||spent||!!error} onClick={()=>void load(cursor)}>Load more activity escrows</button>:null}
  <button type="button" className="btn-primary px-3 py-2 text-sm" disabled={!ready||busy||!counter||rows.length<1||rows.length>32} onClick={review}>Review owner redemptions ({rows.length})</button>
  {spent?<p role="status" className="text-xs">These sources were redeemed. Refresh to view current escrows.</p>:null}
  <p className="text-xs text-muted">Selections may need to be smaller to fit transaction size or execution limits.</p>
  <TxConfirmDrawer open={intent!==null} intent={intent} onClose={()=>setIntent(null)} onConfirmed={()=>{setSpent(true);setSelected([]);setIntent(null);}} confirmLabel="Confirm owner activity redemption"/>
 </section>;
}

"use client";
import { useState } from "react";
import type { Offer, TxIntent } from "@aggro/types";
import { marketOrderCan } from "@aggro/types";
import { formatAda, isTokenRiotRawPeerOffer, tokenRiotRawPeerIntent, tokenRiotRawPeerTarget } from "@aggro/tx";
import { controlsPayment, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError } from "@/lib/listing-access";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { useMarketOrderWallet } from "@/lib/use-market-order-wallet";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import { NativeAssets } from "./native-assets";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { useWalletSession } from "./wallet-session";
import { useTradingUnavailable } from "./trading-status";

export function TokenRiotRawPeerActions({offer}:{offer:Offer}){
 const session=useWalletSession();return <ScopedRawPeer key={JSON.stringify([walletSessionKey(session),offer])} offer={offer}/>;
}
function ScopedRawPeer({offer}:{offer:Offer}){
 const session=useWalletSession(),network=connectedNetworkError(session),trading=useTradingUnavailable(),balances=useMarketOrderWallet(JSON.stringify(offer));
 const [review,setReview]=useState<{intent:TxIntent;scope:string}|null>(null),[error,setError]=useState<string|null>(null);
 const owner=controlsPayment(sessionIdentity(session),offer.offeror),connected=session.isConnected&&session.connectedChain==="cardano"&&Boolean(session.address)&&!network;
 let targetError:string|undefined;if(!owner&&session.address){try{tokenRiotRawPeerTarget(offer,session.address);}catch(cause){targetError=cause instanceof Error?cause.message:"The original peer is unavailable.";}}
 const forbidden=offer.marketOrder?.source.value.assets?.some(a=>isAggroFeeReceiptUnit(a.unit));
 const ready=connected&&balances.value!==null&&BigInt(balances.value.lovelace)>0n&&!balances.busy&&!trading;
 const canAccept=ready&&!owner&&!targetError&&!forbidden&&marketOrderCan(offer,"acceptOffer"),canCancel=ready&&owner&&marketOrderCan(offer,"cancelOffer");
 const refresh=async()=>{setReview(null);setError(null);await balances.refresh();};
 const confirm=(action:"accept-offer"|"cancel-offer")=>{if(!session.address||!(action==="accept-offer"?canAccept:canCancel))return;try{setError(null);setReview({intent:tokenRiotRawPeerIntent(offer,action,session.address),scope:balances.scope});}catch(cause){setError(cause instanceof Error?cause.message:"The exchange review is unavailable.");}};
 if(!isTokenRiotRawPeerOffer(offer)||!offer.marketOrder||!offer.targetSourceOrder)return null;
 const peer=offer.targetSourceOrder,intent=review?.scope===balances.scope?review.intent:null;
 return <div className="min-w-0 basis-full space-y-3" data-testid="tokenriot-raw-peer-actions">
  <p className="text-xs font-medium">Existing native Offering and ADA peer</p>
  <div className="min-w-0 space-y-1 rounded-md border border-border p-3"><p className="break-all text-xs">Native Offering goes to peer owner: {peer.refundAddress}</p><NativeAssets assets={offer.marketOrder.source.value.assets??[]} label="Complete native Offering value"/><p className="text-xs">{formatAda(offer.marketOrder.source.value.lovelace,"cardano")} ADA accompanies this original Value.</p></div>
  <div className="min-w-0 space-y-1 rounded-md border border-border p-3"><p className="break-all text-xs">Original peer ADA goes to Offering maker: {offer.offeror}</p><p className="text-xs tabular">{formatAda(peer.source.value.lovelace,"cardano")} ADA</p><p className="break-all text-xs text-muted">Original peer: {peer.source.ref.txHash}#{peer.source.ref.index}</p></div>
  <p className="text-xs text-muted">Both exact existing sources are consumed. This exchange creates no new Token Riot order. Current venue fees, network fees and minimum output funding are reviewed separately. No Aggro service fee applies.</p>
  <div className="flex flex-wrap items-center gap-2">{connected?<button type="button" className="btn-ghost px-3 py-2 text-xs" disabled={balances.busy} aria-busy={balances.busy} onClick={()=>void refresh()}>{balances.busy?"Refreshing wallet funding…":"Refresh wallet funding"}</button>:<button type="button" className="btn-ghost px-3 py-2 text-xs" onClick={()=>session.openConnect({chain:"cardano"})}>Connect Cardano wallet</button>}{owner?<button type="button" className="btn-down px-3 py-2 text-xs" disabled={!canCancel} onClick={()=>confirm("cancel-offer")}>Cancel complete Offering</button>:<button type="button" className="btn-up px-3 py-2 text-xs" disabled={!canAccept} onClick={()=>confirm("accept-offer")}>Review original raw exchange</button>}</div>
  <p aria-live="polite" className="break-words text-xs text-muted">{network??trading??error??balances.error??(forbidden?"Fee authorization receipts cannot be traded in this Offering.":targetError??(!balances.value?"Refresh ordinary wallet funding before reviewing this exchange.":owner?"Cancellation returns the complete original Offering Value.":"Review both original source identities and full raw Values before signing."))}</p>
  <TxConfirmDrawer open={intent!==null} intent={intent} onClose={()=>setReview(null)} confirmLabel={intent?.kind==="cancel-offer"?"Confirm cancel":"Confirm original raw exchange"}/>
 </div>;
}

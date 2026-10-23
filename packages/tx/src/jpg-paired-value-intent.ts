import type { Listing, MarketPaymentSelection, TxIntent } from "@aggro/types";
import { marketProfileCan } from "@aggro/types";
import { assertMarketOrderManifest, resolveMarketOrderPayments } from "./market-order-manifest.ts";
import { jpgValuePaymentKey } from "./jpg-value-ask.ts";
import { isValueOffer, valueOfferIntent } from "./value-offer-intent.ts";

export function jpgPairedValueIntent(offer:Parameters<typeof isValueOffer>[0],listing:Listing,wallet:string,selected:readonly MarketPaymentSelection[],walletAddresses:readonly string[]=[]):TxIntent{
 const source=listing.marketOrder;
 if(!isValueOffer(offer)||!source||listing.venue!=="jpg-v2"||listing.marketProfile!=="jpg-v2-swap"||source.profile!=="jpg-v2-swap"||!marketProfileCan(source.profile,"acceptOffer")||source.source.ref.txHash!==listing.utxo.txHash||source.source.ref.index!==listing.utxo.index||source.source.address!==listing.marketAddress||source.makerAuthority!==jpgValuePaymentKey(wallet)||source.makerAuthority===offer.marketOrder?.makerAuthority)throw new Error("Choose the exact JPG source controlled by this wallet.");
 assertMarketOrderManifest(source);
 const intent=valueOfferIntent(offer,"accept-offer",wallet,selected,walletAddresses),payments=resolveMarketOrderPayments(offer.marketOrder!,selected),remaining=new Map((source.source.value.assets??[]).map(a=>[a.unit,BigInt(a.quantity)]));
 for(const p of payments)for(const a of p.value.assets??[]){const q=remaining.get(a.unit)??0n;remaining.set(a.unit,q>BigInt(a.quantity)?q-BigInt(a.quantity):0n);}
 const returned=[...remaining].filter(([,q])=>q>0n).sort(([a],[b])=>a.localeCompare(b)).map(([unit,q])=>({unit,quantity:q.toString()}));
 intent.description="Use the complete listed JPG source and explicit wallet supplements for this existing offer";
 intent.payouts.push({address:source.refundAddress,lovelace:source.source.value.lovelace,...(returned.length?{assets:returned}:{}),label:"Source escrow returned to owner",side:"info"});
 intent.notes.push("The source owner's required signer withdraws that source through C1; its original commercial obligations are waived.","Only requested raw quantities leave the source. All original source ADA and unselected native assets return to its authenticated owner. Ordinary wallet supplements, current minimums and the network fee are reviewed separately.");
 intent.build={action:"accept-offer",offer,listing,selectedPayments:structuredClone([...selected])};
 return intent;
}

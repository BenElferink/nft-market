import type {TxIntent} from "@aggro/types";
import {NativeAssets} from "./native-assets";
import {formatAda} from "@aggro/tx";

/** One explicit source partition per cancellation, without a sale-price split. */
export function CnftEscrowBatchReview({intent}:{intent:TxIntent}){
 const b=intent.build;if(b?.action!=="cancel-offer"||!b.offers?.length||b.offer.marketProfile!=="cnft-v3-escrow"||!b.offers.every(offer=>offer.marketProfile==="cnft-v3-escrow"))return null;
 return <section className="min-w-0 space-y-3" aria-label="Selected CNFT escrow sources" data-testid="cnft-escrow-source-review">
  <p className="text-sm font-medium">{b.offers.length} existing sources to cancel</p>
  <ol className="min-w-0 space-y-3">{b.offers.map(offer=>{const m=offer.marketOrder;return <li key={`${offer.utxo.txHash}#${offer.utxo.index}`} className="min-w-0 space-y-2 rounded-lg border border-border p-3">
   <p className="break-all text-xs">Source: {offer.utxo.txHash}#{offer.utxo.index}</p>
   {m?<><p className="text-xs tabular">Original source ADA: {formatAda(m.source.value.lovelace,"cardano")}</p><NativeAssets assets={m.source.value.assets??[]} label={`Original assets in source ${offer.utxo.index}`}/>
    {m.sourceAllocations?.map((row,i)=><div key={i} className="min-w-0 space-y-1"><p className="break-all text-xs">{row.role==="burn"?"Bid witness tokens burned":row.role==="maker"?"Complete owner refund":"Source allocation"}{row.address?`: ${row.address}`:""}</p>{row.value.lovelace!=="0"?<p className="text-xs tabular">{formatAda(row.value.lovelace,"cardano")} ADA</p>:null}<NativeAssets assets={row.value.assets??[]} label={`Source ${offer.utxo.index} ${row.role} assets`}/></div>)}
   </>:<p className="text-xs text-muted">Resolving the original Value and complete owner refund before confirmation.</p>}
  </li>;})}</ol>
 </section>;
}

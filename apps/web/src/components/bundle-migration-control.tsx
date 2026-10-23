"use client";

import { useId, useState } from "react";
import { displayAssetName, type Listing } from "@aggro/types";
import { migrateIntent } from "@aggro/tx";
import { parseAdaAmount } from "@/lib/sanitize";
import { listingAccessForSession } from "@/lib/listing-access";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { useWalletSession } from "./wallet-session";
import { TxConfirmDrawer } from "./tx-confirm-drawer";

export function BundleMigrationControl({listing,compact=false}:{listing:Listing;compact?:boolean}) {
 const session=useWalletSession();
 return <MigrationTargets key={JSON.stringify([listing.utxo,listing.marketOrder?.source,walletSessionKey(session)])} listing={listing} compact={compact}/>;
}
function MigrationTargets({listing,compact}:{listing:Listing;compact:boolean}) {
 const session=useWalletSession(),prefix=useId();
 const [open,setOpen]=useState(false),[review,setReview]=useState(false),[prices,setPrices]=useState<Record<string,string>>({});
 if(!listingAccessForSession(listing,session).canMigrate)return null;
 const candidates=(listing.marketOrder?.source.value.assets??[{unit:listing.asset.unit,quantity:listing.asset.quantity}]).filter(a=>a.quantity==="1"&&!/^(000643b0|0014df10|001bc280)/.test(a.unit.slice(56))).sort((a,b)=>a.unit.localeCompare(b.unit));
 const items=candidates.flatMap(a=>{const price=parseAdaAmount(prices[a.unit]??"");return "lovelace" in price&&price.lovelace>0n&&price.lovelace<=0xffffffffffffffffn?[{unit:a.unit,quantity:"1",priceLovelace:price.lovelace.toString(),name:displayAssetName(a.unit.slice(56),"Empty asset name")}]:[];});
 const hasInvalid=candidates.some(a=>prices[a.unit]&&!items.some(item=>item.unit===a.unit)),ready=items.length>0&&items.length<=10&&!hasInvalid;
 const intent=ready?migrateIntent(listing,items):null;
 return <div className="min-w-0 space-y-2">
  <button type="button" className={compact?"btn-primary max-w-full whitespace-normal px-2.5 py-1 text-xs":"btn-ghost px-4 py-2 text-sm"} aria-expanded={open} onClick={()=>setOpen(value=>!value)} disabled={!candidates.length}>Migrate to Aggro</button>
  {open?<fieldset className="min-w-0 space-y-3 rounded-md border border-border p-3">
   <legend className="px-1 text-xs font-medium">Choose new Aggro listings</legend>
   <p className="text-xs text-muted">Enter an ADA price for each asset to relist. Leave the others blank. Each chosen asset must have one unique live unit. Every unselected unit and the complete source ADA return to your wallet.</p>
   {candidates.map(a=>{const id=`${prefix}-${a.unit}`,invalid=Boolean(prices[a.unit]&&!items.some(item=>item.unit===a.unit));return <div key={a.unit} className="min-w-0 space-y-1"><label htmlFor={id} className="block break-all text-xs">{displayAssetName(a.unit.slice(56),"Empty asset name")} · {a.unit}<span className="block">New price (ADA)</span></label><input id={id} aria-invalid={invalid} inputMode="decimal" autoComplete="off" maxLength={30} className="w-full min-w-0 rounded-md border border-border bg-background p-2 text-sm tabular" value={prices[a.unit]??""} onChange={event=>{setReview(false);setPrices(old=>({...old,[a.unit]:event.target.value}));}}/></div>;})}
   <p aria-live="polite" className="text-xs text-muted">{items.length>10?"Choose at most ten new listings.":hasInvalid?"Enter positive ADA prices with at most six decimal places.":`${items.length} new Aggro ${items.length===1?"listing":"listings"} selected. The creation fee counts these listings.`}</p>
   <button type="button" className="btn-primary px-4 py-2 text-sm" disabled={!ready} onClick={()=>setReview(true)}>Review migration</button>
  </fieldset>:null}
  <TxConfirmDrawer open={review&&intent!==null} onClose={()=>setReview(false)} intent={intent} confirmLabel="Confirm migrate"/>
 </div>;
}

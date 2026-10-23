import type { CNFTExchangeCounter,MarketOrderValue,TxIntent } from "@aggro/types";
const valueKey=(v:MarketOrderValue)=>JSON.stringify([v.lovelace,[...v.assets??[]].sort((a,b)=>a.unit.localeCompare(b.unit)).map(a=>[a.unit,a.quantity])]);
export function cnftExchangeCounterIdentity(c:CNFTExchangeCounter|undefined):string{return c?JSON.stringify([c.source.ref,c.source.address,c.source.datumHash,valueKey(c.source.value),c.count,c.activityUnit,c.rewardUnit,c.rewardRate]):"";}
export function assertCnftExchangePreparedReview(before:TxIntent,after:TxIntent):void{
 const b=before.build;if(b?.action!=="redeem-activity")return;const a=after.build;
 const changed=()=>{throw new Error("The selected Activity sources, owners, counter or exact redemption partition changed. Open a fresh review.");};
 if(a?.action!=="redeem-activity"||before.kind!==after.kind||before.aggroService||after.aggroService||before.venue!==after.venue||b.escrows.length<1||b.escrows.length>32||b.escrows.length!==a.escrows.length||!a.exchangeCounter||b.exchangeCounter&&cnftExchangeCounterIdentity(b.exchangeCounter)!==cnftExchangeCounterIdentity(a.exchangeCounter))return changed();
 const c=a.exchangeCounter,rewards=new Map<string,bigint>();let burn=0n;const seen=new Set<string>();
 try{
  if(c.rewardRate!=="1"||c.activityUnit.slice(56)!=="4143544956495459"||!["9902279d9e834859a5fca5b9a334d070aa1ae686be2f49407aae5ea9","525da7e55559e091dd6ed93c115c4b7d53c6416bc7de07af9587daee"].includes(c.activityUnit.slice(0,56))||c.rewardUnit!=="6cfbfedd8c8ea23d264f5ae3ef039217100c210bb66de8711f21c903434e4654")return changed();
  seen.add(`${c.source.ref.txHash}#${c.source.ref.index}`);
  for(let i=0;i<a.escrows.length;i++){
   const old=b.escrows[i]!,o=a.escrows[i]!,m=o.marketOrder,n=old.marketOrder,key=`${o.utxo.txHash}#${o.utxo.index}`;if(seen.has(key)||!m||!n||o.marketProfile!=="cnft-v3-exchanger"||o.venue!=="cnftio"||m.refundAddress!==n.refundAddress||m.makerAuthority!==n.makerAuthority||JSON.stringify(m.source.ref)!==JSON.stringify(n.source.ref)||m.source.address!==n.source.address||m.source.datumHash!==n.source.datumHash||valueKey(m.source.value)!==valueKey(n.source.value)||m.offered.length||m.obligations.length||m.walletFunding?.length)return changed();seen.add(key);
   const q=BigInt(m.source.value.assets?.find(v=>v.unit===c.activityUnit)?.quantity??"0");if(q<=0n)return changed();burn+=q;rewards.set(m.refundAddress,(rewards.get(m.refundAddress)??0n)+q);
   const allocations=m.sourceAllocations;if(!allocations||allocations.length!==2||allocations[0]!.role!=="maker"||allocations[0]!.address!==m.refundAddress||valueKey(allocations[0]!.value)!==valueKey({lovelace:m.source.value.lovelace,assets:m.source.value.assets?.filter(v=>v.unit!==c.activityUnit)})||allocations[1]!.role!=="burn"||allocations[1]!.address!==undefined||valueKey(allocations[1]!.value)!==valueKey({lovelace:"0",assets:[{unit:c.activityUnit,quantity:q.toString()}]}))return changed();
  }
  if(c.burnQuantity!==burn.toString()||c.nextCount!==(BigInt(c.count)+burn).toString()||c.rewards.length!==rewards.size)return changed();const got=new Set<string>();for(const p of c.rewards){if(got.has(p.address)||!rewards.has(p.address)||valueKey(p.value)!==valueKey({lovelace:"0",assets:[{unit:c.rewardUnit,quantity:rewards.get(p.address)!.toString()}]}))return changed();got.add(p.address);}
  const assets=[...c.source.value.assets??[]].map(v=>v.unit===c.rewardUnit?{...v,quantity:(BigInt(v.quantity)-burn).toString()}:v).filter(v=>v.quantity!=="0");if(assets.some(v=>BigInt(v.quantity)<0n)||valueKey(c.continuationValue)!==valueKey({lovelace:c.source.value.lovelace,assets}))return changed();
 }catch{return changed();}
}

import { Assets, Data } from "@evolution-sdk/evolution";
import type { Payout } from "@aggro/types";
import type { TokenRiotAuthenticatedOrder, TokenRiotInput } from "./tokenriot-market.ts";
import type { TokenRiotCompletePlan } from "./tokenriot-complete-value.ts";
import { normalizeForeignOutput, type ForeignTerms } from "./foreign-settlement.ts";

/** Only C4/C0 use this structural fallback: unused PaymentData stays typed and
 * original, while the actually-used target and signed flag remain explicit. */
export function tokenRiotTypedOffering(data: Data.Data): (TokenRiotAuthenticatedOrder["datum"] & {recoveryTerms:true}) | null {
  const fields = (v: Data.Data | undefined, index: bigint, n: number) => v instanceof Data.Constr && v.index===index && v.fields.length===n ? v.fields : null;
  const bytes = (v: Data.Data | undefined, maximum: number) => v instanceof Uint8Array && v.length<=maximum ? v : null;
  const signed = (v: Data.Data | undefined) => typeof v==="bigint" && v>-(1n<<256n) && v<(1n<<256n) ? v : null;
  const hex = (v: Uint8Array) => Array.from(v,b=>b.toString(16).padStart(2,"0")).join("");
  const f=fields(data,2n,4),owner=f&&fields(f[0],0n,2),target=f&&fields(f[1],0n,2),flag=f&&fields(f[2],0n,1),payment=f&&fields(f[3],0n,4);
  const key=owner&&bytes(owner[0],28),stake=owner&&bytes(owner[1],28),hash=target&&bytes(target[0],32),index=target?.[1];
  const policy=payment&&bytes(payment[0],4096),name=payment&&bytes(payment[1],4096),amount=payment&&signed(payment[2]),anyToken=payment&&signed(payment[3]),exit=flag&&signed(flag[0]);
  if(!key||key.length!==28||!stake||stake.length!==0&&stake.length!==28||!hash||hash.length!==32||typeof index!=="bigint"||index<0n||index>0xffffffffn||!policy||!name||amount===null||anyToken===null||exit===null)return null;
  return {kind:"offer",recoveryTerms:true,owner:{payment:hex(key),stake:hex(stake)},target:{txHash:hex(hash),index:Number(index)},flag:exit,payment:{policyId:hex(policy),assetName:hex(name),amount,anyToken}};
}

export const tokenRiotRawPeerLabel = (label:string) => label==="Seller" ? "Complete native Offering to peer owner" : label==="NFT delivery" || label==="ADA with the offeror's NFT" ? "Original peer ADA to Offering maker" : label;
const rawAssets=(assets:Assets.Assets)=>Assets.getUnits(assets).filter(unit=>unit!=="lovelace").sort().map(unit=>({unit,quantity:Assets.getByUnit(assets,unit).toString()}));

export function tokenRiotRawPeerView(plan:TokenRiotCompletePlan,protocol:Parameters<typeof normalizeForeignOutput>[1],wallet:string,primary:TokenRiotInput){
  if(!plan.targetManifest||plan.targetManifest.offered.length||!plan.manifest.offered.length)throw new Error("The complete raw Token Riot pair changed.");
  let minimum=0n;
  const ordered=[...plan.outputs.filter(p=>p.label!=="NFT delivery"),...plan.outputs.filter(p=>p.label==="NFT delivery")];
  const outputs=ordered.map(p=>{let assets=Assets.fromLovelace(p.lovelace);for(const a of p.assets)assets=Assets.merge(assets,Assets.fromHexStrings(a.unit.slice(0,56),a.unit.slice(56),BigInt(a.quantity)));const out=normalizeForeignOutput({address:p.address,assets,label:tokenRiotRawPeerLabel(p.label)},protocol);minimum+=Assets.lovelaceOf(out.assets)-p.lovelace;return out;});
  const terms:ForeignTerms={payouts:outputs.map(p=>({address:p.address,lovelace:Assets.lovelaceOf(p.assets).toString(),label:p.label,...(rawAssets(p.assets).length?{assets:rawAssets(p.assets)}:{})})),sellerLovelace:"0",royaltyLovelace:"0",venueFeeLovelace:plan.venueFeeLovelace.toString(),depositLovelace:primary.lovelace.toString(),escrowLovelace:primary.lovelace.toString(),nftDepositLovelace:"0"};
  const payouts:Payout[]=plan.outputs.map(p=>({address:p.address,lovelace:p.lovelace.toString(),assets:p.assets.map(a=>({unit:a.unit,quantity:a.quantity.toString()})),label:tokenRiotRawPeerLabel(p.label),side:p.label==="Seller"?"credit":p.label==="NFT delivery"?"info":"debit"}));
  if(minimum>0n)payouts.push({address:wallet,lovelace:minimum.toString(),label:"Additional output funding",side:"debit"});
  return {outputs,terms,payouts,minimum};
}

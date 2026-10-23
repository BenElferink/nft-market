import { Address, Assets, Data, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { MarketOrderManifest, Payout } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPlutus, JPG_FEE_ADDRESS, JPG_V3_HASH, jpgPayoutTag } from "./jpg-market.ts";
import { normalizeForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";
import { jpgValuePaymentKey, type JpgValueSource } from "./jpg-value-ask.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderAssets } from "./market-order-manifest.ts";
import { addressFromPaymentStake } from "./scripts.ts";

export type JpgV3Basket = { source: JpgValueSource; manifest: MarketOrderManifest; labels: string[]; fee: bigint; price: bigint };
export type JpgV3BasketSettlement = ForeignSettlement & { order: JpgV3Basket; manifest: MarketOrderManifest; priceAssets: never[]; buyerAddress: string; requiredSigner: string; funding: bigint; minimumFunding: bigint; action: "buy" | "unlist" };
const fields = (data: Data.Data | undefined, index: bigint, length: number) => data instanceof Data.Constr && data.index === index && data.fields.length === length ? data.fields : null;
const maximum = 0xffffffffffffffffn;
const rawAssets = (assets: Assets.Assets) => Assets.getUnits(assets).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(assets, unit).toString() }));

/** Published V3: C0[List<C0[Address,positive ADA]>,owner28]. No Value price ABI. */
export function parseJpgV3Basket(source: JpgValueSource): JpgV3Basket {
 const address = Address.fromBech32(source.sourceAddress);
 if (source.network !== "mainnet" || address.networkId !== 1 || address.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(address.paymentCredential) !== JPG_V3_HASH || source.referenceScript || source.inputAssets.length === 0) throw new Error("JPG V3 requires its exact existing mainnet ask source.");
 const digest = bytesToHex(blake2b(hexToBytes(source.datumCbor), { dkLen:32 }));
 if (source.datumType !== "hash" && source.datumType !== "inline") throw new Error("JPG V3 requires authenticated original datum bytes.");
 const raw=authenticateDatum(source.datumCbor,source.datumHash ?? digest).data, datum=fields(raw,0n,2), owner=datum?.[1] instanceof Uint8Array ? bytesToHex(datum[1]) : "", rows=datum?.[0];
 if (owner.length!==56||!Array.isArray(rows)||rows.length<1||rows.length>80) throw new Error("Invalid JPG V3 owner or ordered ADA payouts.");
 const manifest:MarketOrderManifest={version:1,orderId:canonicalMarketOrderId("jpg-v3-ask",source.sourceRef),network:"mainnet",profile:"jpg-v3-ask",source:{ref:{...source.sourceRef},address:source.sourceAddress,datumHash:digest,value:{lovelace:source.inputLovelace.toString(),assets:source.inputAssets.map(a=>({...a})).sort((a,b)=>a.unit.localeCompare(b.unit))}},makerAuthority:owner,refundAddress:addressFromPaymentStake(owner,null,"mainnet"),offered:source.inputAssets.map(a=>({...a})).sort((a,b)=>a.unit.localeCompare(b.unit)),obligations:[]};
 const labels:string[]=[];
 let sum=0n,hasOwner=false;
 for (const [index,row] of rows.entries()) {
  const payout=fields(row,0n,2),recipient=payout ? addressFromPlutus(payout[0]!,"mainnet") : null, amount=payout?.[1];
  if (!recipient||typeof amount!=="bigint"||amount<=0n||amount>maximum) throw new Error("JPG V3 requires executable positive ledger ADA payouts.");
  const key=Address.fromBech32(recipient).paymentCredential,label=recipient===JPG_FEE_ADDRESS ? "Venue fee" : key._tag==="KeyHash"&&KeyHash.toHex(key)===owner ? "Seller" : "Collection royalties";
  if(label==="Seller"&&!hasOwner) { manifest.refundAddress=recipient;hasOwner=true; }
  manifest.obligations.push({payoutIndex:index,address:recipient,exact:{lovelace:amount.toString()}});
  labels.push(label);sum+=amount;
 }
 const fee=sum*50n/49n/50n;
 if(fee>maximum) throw new Error("JPG V3 tagged fee cannot fit one ledger output.");
 assertMarketOrderManifest(manifest);
 return {source,manifest,labels,fee,price:sum+fee};
}

export function planJpgV3Basket(source:JpgValueSource,wallet:string,protocol:ProtocolParameters,action:"buy"|"unlist"="buy"):JpgV3BasketSettlement {
 const order=parseJpgV3Basket(source),requiredSigner=jpgValuePaymentKey(wallet);
 if(!requiredSigner||action==="buy"&&(requiredSigner===order.manifest.makerAuthority||order.manifest.obligations.some(p=>jpgValuePaymentKey(p.address)===requiredSigner))||action==="unlist"&&requiredSigner!==order.manifest.makerAuthority) throw new Error("JPG V3 wallet authority conflicts with the requested branch.");
 if(action==="unlist") {
  const returned=normalizeForeignOutput({address:wallet,assets:marketOrderAssets(order.manifest.source.value),label:"Returned to you"},protocol),deposit=Assets.lovelaceOf(returned.assets);
  return {action,order,manifest:order.manifest,priceAssets:[],buyerAddress:wallet,requiredSigner,outputs:[returned],price:order.price,seller:0n,royalty:0n,venueFee:0n,deposit,nftDeposit:0n,funding:deposit-source.inputLovelace,minimumFunding:deposit-source.inputLovelace,terms:{payouts:[],sellerLovelace:"0",royaltyLovelace:"0",venueFeeLovelace:"0",depositLovelace:deposit.toString(),escrowLovelace:source.inputLovelace.toString(),nftDepositLovelace:"0"}};
 }
 const manifest:MarketOrderManifest={...order.manifest,sourceAllocations:[{role:"taker",address:wallet,value:{lovelace:"0",assets:order.manifest.offered.map(a=>({...a}))}},{role:"maker",address:order.manifest.refundAddress,value:{lovelace:source.inputLovelace.toString()}}]};
 assertMarketOrderManifest(manifest);
 const outputs=[normalizeForeignOutput({address:JPG_FEE_ADDRESS,assets:Assets.fromLovelace(order.fee),datum:jpgPayoutTag(source.sourceRef),label:"Venue fee"},protocol),...order.manifest.obligations.map((p,i)=>normalizeForeignOutput({address:p.address,assets:Assets.fromLovelace(BigInt(p.exact.lovelace)),label:order.labels[i]!},protocol))];
 const refund=normalizeForeignOutput({address:manifest.refundAddress,assets:Assets.fromLovelace(source.inputLovelace),label:"Source escrow returned to owner"},protocol);outputs.push(refund);
 const nftOutput=normalizeForeignOutput({address:wallet,assets:marketOrderAssets({lovelace:"2000000",assets:manifest.offered}),label:"Assets delivered to you"},protocol),deposit=Assets.lovelaceOf(refund.assets),nftDeposit=Assets.lovelaceOf(nftOutput.assets),funding=outputs.reduce((sum,p)=>sum+Assets.lovelaceOf(p.assets),nftDeposit)-source.inputLovelace,minimumFunding=funding-order.price-nftDeposit;
 if(outputs.some(p=>Assets.lovelaceOf(p.assets)>maximum)||nftDeposit>maximum) throw new Error("JPG V3 output exceeds ledger ADA bounds.");
 const total=(label:string)=>order.manifest.obligations.reduce((sum,p,i)=>sum+(order.labels[i]===label ? BigInt(p.exact.lovelace) : 0n),0n),seller=total("Seller"),royalty=total("Collection royalties"),venueFee=order.fee+total("Venue fee");
 return {action,order,manifest,priceAssets:[],buyerAddress:wallet,requiredSigner,outputs,nftOutput,price:order.price,seller,royalty,venueFee,deposit,nftDeposit,funding,minimumFunding,terms:{payouts:outputs.map(p=>({address:p.address,lovelace:Assets.lovelaceOf(p.assets).toString(),label:p.label})),sellerLovelace:seller.toString(),royaltyLovelace:royalty.toString(),venueFeeLovelace:venueFee.toString(),depositLovelace:deposit.toString(),escrowLovelace:source.inputLovelace.toString(),nftDepositLovelace:nftDeposit.toString()}};
}
export function jpgV3BasketPresentation(plan:JpgV3BasketSettlement):Payout[] {
 if(plan.action==="unlist") return [{address:plan.buyerAddress,lovelace:plan.deposit.toString(),assets:rawAssets(plan.outputs[0]!.assets),label:"Returned to you",side:"info"},{address:"",lovelace:plan.price.toString(),label:"Ask",side:"info"},...(plan.minimumFunding>0n ? [{address:plan.buyerAddress,lovelace:plan.minimumFunding.toString(),label:"Additional output funding",side:"debit" as const}] : [])];
 const rows:Payout[]=[{address:JPG_FEE_ADDRESS,lovelace:plan.order.fee.toString(),label:"Venue fee",side:"debit"},...plan.order.manifest.obligations.map((p,i)=>({address:p.address,lovelace:p.exact.lovelace,label:plan.order.labels[i]!,side:"debit" as const}))];
 rows.push({address:plan.manifest.refundAddress,lovelace:plan.deposit.toString(),label:"Source escrow returned to owner",side:"info"});
 if(plan.minimumFunding>0n) rows.push({address:plan.buyerAddress,lovelace:plan.minimumFunding.toString(),label:"Additional output funding",side:"debit"});
 rows.push({address:plan.buyerAddress,lovelace:plan.nftDeposit.toString(),label:"ADA with received assets",side:"debit"},{address:plan.buyerAddress,lovelace:"0",assets:plan.manifest.offered,label:"Assets delivered to you",side:"credit"});
 return rows;
}

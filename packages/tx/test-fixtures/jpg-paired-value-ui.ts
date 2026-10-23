import { Data, ScriptHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { Listing, Offer } from "@aggro/types";
import { scriptAddressFromHash } from "../src/scripts.ts";
import { JPG_V2_HASH,plutusAddress } from "../src/jpg-market.ts";
import { parseJpgPairedSource } from "../src/jpg-paired-value.ts";
import { parseJpgValueOffer } from "../src/jpg-value-offer.ts";
import { bytesToHex,hexToBytes } from "../src/hex.ts";
export { actor,alternate,maker,policy,unit,walletRow } from "./value-offer-ui.ts";
import { actor,maker,makerKey,policy,unit } from "./value-offer-ui.ts";
const c=(...fields:Data.Data[])=>new Data.Constr({index:0n,fields});
export function jpgPairFixture(exact=7n,wild=3n,unpriced=false){
 const address=scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH),"mainnet"),incidental="dd".repeat(28),raw=Data.toCBORHex(c(hexToBytes(makerKey),[c(plutusAddress(maker),new Map<Data.Data,Data.Data>([[hexToBytes(policy),c(wild,new Map([[new Uint8Array(),exact]]))],[new Uint8Array(),c(0n,new Map([[new Uint8Array(),9000000n]]))]]))]));
 const offerSource={sourceAddress:address,sourceRef:{txHash:"88".repeat(32),index:1},datumType:"hash" as const,datumCbor:raw,datumHash:bytesToHex(blake2b(hexToBytes(raw),{dkLen:32})),inputAssets:[],inputLovelace:100000000n,network:"mainnet" as const},o=parseJpgValueOffer(offerSource);
 const askRaw=Data.toCBORHex(c(hexToBytes("77".repeat(28)),unpriced?[]:[c(plutusAddress(actor),new Map([[hexToBytes(incidental),c(0n,new Map([[new Uint8Array(),999n]]))]]))]));
 const askSource={sourceAddress:address,sourceRef:{txHash:"a0".repeat(32),index:0},datumType:"hash" as const,datumCbor:askRaw,datumHash:bytesToHex(blake2b(hexToBytes(askRaw),{dkLen:32})),inputAssets:[{unit,quantity:"7"},{unit:incidental,quantity:"18446744073709551615"}],inputLovelace:4000000n,network:"mainnet" as const},a=parseJpgPairedSource(askSource);
 const listing:Listing={id:"jpg-pair-source",venue:"jpg-v2",chain:"cardano",utxo:askSource.sourceRef,marketProfile:"jpg-v2-swap",marketAddress:address,marketOwnerKey:a.manifest.makerAuthority,marketOrder:a.manifest,...(unpriced?{recoveryOnly:true}:{}),seller:a.manifest.refundAddress,priceLovelace:"0",asset:{unit,policyId:policy,assetName:"",quantity:"7"},collectionPolicyId:policy,name:"Complete source",image:""};
 const offer:Offer={id:"jpg-pair-offer",venue:"jpg-v2",chain:"cardano",utxo:offerSource.sourceRef,marketProfile:"jpg-v2-swap",marketAddress:address,marketOrder:o.manifest,kind:"asset",policyId:policy,assetName:"",amountLovelace:o.price.toString(),offeror:o.manifest.refundAddress};
 return {offer,listing,askSource,offerSource,incidental};
}

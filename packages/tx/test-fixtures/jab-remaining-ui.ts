import {Data,ScriptHash} from "@evolution-sdk/evolution";
import type {Listing,TxIntent} from "@aggro/types";
import {blake2b} from "@noble/hashes/blake2.js";
import {JAB_LEGACY_HASH,planJabLegacyPurchase} from "../src/jab-legacy.ts";
import {jabAddressData,jabAddressFromBech32,jabAddressToBech32} from "../src/jab-market.ts";
import {jabLegacySourceFromUtxo} from "../src/jab-legacy-settlement.ts";
import {jabLegacySourceManifest} from "../src/jab-remaining-value.ts";
import {decodeUTxO} from "../src/public-provider.ts";
import {authenticateDatum} from "../src/datum-witness.ts";
import {bytesToHex,hexToBytes} from "../src/hex.ts";
import {addressFromPaymentStake,scriptAddressFromHash} from "../src/scripts.ts";
export const buyer=addressFromPaymentStake("77".repeat(28),null,"mainnet"),owner=jabAddressToBech32({payment:{kind:"key",hash:"11".repeat(28)},stake:null,pointer:{slot:2498243,txIndex:27,certIndex:3}}),unit="aa".repeat(28),incidental="99".repeat(28);
export function jabRemainingFixture(){const c=(...fields:Data.Data[])=>new Data.Constr({index:0n,fields}),raw=Data.toCBORHex(c(jabAddressData(jabAddressFromBech32(owner)),100000000n,c(hexToBytes(unit),new Uint8Array()),new Data.Constr({index:1n,fields:[]}))),hash=bytesToHex(blake2b(hexToBytes(raw),{dkLen:32})),assets=[{unit,quantity:"1"},{unit:incidental,quantity:"18446744073709551615"}],source=decodeUTxO({txHash:"cc".repeat(32),index:0,address:scriptAddressFromHash(ScriptHash.fromHex(JAB_LEGACY_HASH),"mainnet"),lovelace:"2000000",assets,datumType:"hash",datumHash:hash,datum:raw}),witness=authenticateDatum(raw,hash),plan=planJabLegacyPurchase(jabLegacySourceFromUtxo(source,witness,"mainnet")),manifest=jabLegacySourceManifest(source,raw,plan);
 const listing:Listing={id:"job-existing",chain:"cardano",venue:"jamonbread",utxo:manifest.source.ref,marketProfile:"jab-legacy",marketAddress:manifest.source.address,marketOwnerKey:manifest.makerAuthority,marketOrder:manifest,seller:owner,priceLovelace:"100000000",name:"Named NFT",image:"",asset:{unit,policyId:unit,assetName:"",quantity:"1"},collectionPolicyId:unit};
 const buy:TxIntent={kind:"buy",chain:"cardano",venue:"jamonbread",description:"Buy the datum NFT; incidental source assets refund its owner",aggroService:true,notes:[],payouts:[{address:owner,lovelace:"98000000",label:"Seller",side:"debit"},{address:owner,lovelace:"0",assets:[assets[1]!],label:"Native escrow returned to owner",side:"info"},{address:owner,lovelace:"2000000",label:"Source escrow returned to owner",side:"info"}],build:{action:"buy",listings:[listing]}};
 const unlist:TxIntent={kind:"unlist",chain:"cardano",venue:"jamonbread",description:"Recover complete original source",aggroService:false,notes:[],payouts:[{address:owner,lovelace:"2000000",assets,label:"Returned to you",side:"info"}],build:{action:"unlist",listings:[listing]}};return {listing,buy,unlist};}

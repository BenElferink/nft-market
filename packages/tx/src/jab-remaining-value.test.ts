import {Data} from "@evolution-sdk/evolution";
import {describe,it,expect} from "vitest";
import {jabAddressData,jabAddressFromBech32,jabAddressToBech32,jabWithdrawalData,parseJabAddress,type JabAddress} from "./jab-market.ts";
import {jabPointerFromBytes,parseJabPointer} from "./jab-pointer.ts";
describe("JOB complete pointer payouts",()=>{
 it.each([{slot:0,txIndex:0,certIndex:0},{slot:1,txIndex:2,certIndex:3},{slot:0xffffffff,txIndex:0xffff,certIndex:0xffff}])("retains full pointer and withdrawal ABI $slot",pointer=>{for(const kind of ["key","script"] as const){const address:JabAddress={payment:{kind,hash:"11".repeat(28)},stake:null,pointer};expect(jabAddressFromBech32(jabAddressToBech32(address))).toEqual(address);expect(parseJabAddress(jabAddressData(address),false)).toEqual(address);if(kind==="key")expect(jabWithdrawalData({kind:"address",address}).fields[0]).toEqual(jabAddressData(address));}});
 it("rejects negative/overflow/trailing pointers before trade encoding",()=>{expect(parseJabPointer(new Data.Constr({index:1n,fields:[1n,-1n,3n]}))).toBeNull();expect(()=>jabAddressToBech32({payment:{kind:"key",hash:"11".repeat(28)},stake:null,pointer:{slot:0x100000000,txIndex:0,certIndex:0}})).toThrow();expect(()=>jabPointerFromBytes(Uint8Array.of(0,0,0,0))).toThrow();});
});

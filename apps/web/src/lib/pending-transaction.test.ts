import { afterEach, expect, it, vi } from "vitest";
import { pendingTransaction, rememberPending, pendingConfirmed, retryPending } from "./pending-transaction";
import {publicAPI} from "./public-api";
const wallet="addr_wallet";
const entry={kind:"market" as const,hash:"11".repeat(32),wallet,request:{cbor:"aa",witnesses:"bb"}};
afterEach(()=>{sessionStorage.clear();vi.restoreAllMocks();});
it("does not erase newer recovery data when an old confirmation returns late",async()=>{
 rememberPending(entry);
 let resolve!: (value:{confirmed:boolean})=>void;
 const checking=pendingConfirmed(entry,()=>new Promise(r=>{resolve=r;}));
 const newer={...entry,hash:"22".repeat(32)};rememberPending(newer);
 resolve({confirmed:true});expect(await checking).toBe(true);
 expect(pendingTransaction(wallet)).toEqual(newer);
});
it("retains the signed record when status lookup fails",async()=>{
 rememberPending(entry);
 expect(await pendingConfirmed(entry,async()=>{throw new Error("offline");})).toBe(false);
 expect(pendingTransaction(wallet)).toEqual(entry);
});
it("does not complete a saved transaction using another body's confirmation", async () => {
 rememberPending(entry);
 expect(await pendingConfirmed(entry, async () => ({ confirmed: true, txHash: "22".repeat(32) }))).toBe(false);
 expect(pendingTransaction(wallet)).toEqual(entry);
});
it("rejects invalid recovery records before another signature",()=>{
 sessionStorage.setItem(`aggro.pending.v1:${wallet}`,JSON.stringify({...entry,hash:"invalid"}));
 expect(()=>pendingTransaction(wallet)).toThrow(/record is invalid/);
 sessionStorage.setItem(`aggro.pending.v1:${wallet}`," ".repeat(500_001));
 expect(()=>pendingTransaction(wallet)).toThrow(/recovery limit/);
});

it("an explicit retry sends only the original signed request and retains recovery data",async()=>{
 const submit=vi.spyOn(publicAPI,"submitTransaction").mockResolvedValue({txHash:entry.hash});
 rememberPending(entry);
 expect(await retryPending(entry)).toContain("resent");
 expect(submit).toHaveBeenCalledWith({body:entry.request,deadlineMs:35000});
 expect(pendingTransaction(wallet)).toEqual(entry);
});
it("a mismatching or failed expiry proof never clears pending state",async()=>{
 rememberPending(entry);
 expect(await pendingConfirmed(entry,async()=>({confirmed:false}),async()=>({txHash:"22".repeat(32),expiredUnspent:true}))).toBe(false);
 expect(pendingTransaction(wallet)).toEqual(entry);
 expect(await pendingConfirmed(entry,async()=>({confirmed:false}),async()=>{throw new Error("ledger state unavailable");})).toBe(false);
 expect(pendingTransaction(wallet)).toEqual(entry);
});

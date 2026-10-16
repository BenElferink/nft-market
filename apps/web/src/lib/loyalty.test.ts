import { afterEach, expect, it, vi } from "vitest";
const api=vi.hoisted(()=>({challenge:vi.fn(),verify:vi.fn()}));
vi.mock("./public-api",()=>({publicAPI:{loyaltyChallenge:api.challenge,loyaltyVerify:api.verify}}));
import { loyaltyToken,verifyLoyalty,forgetLoyaltyProof } from "./loyalty";
import type { WalletSession } from "@/components/wallet-session";
afterEach(()=>{vi.useRealTimers();vi.clearAllMocks();});
function wallet(address:string){return {address,addresses:[address],stakeAddress:null,networkId:1,canSignData:true,signLoyaltyData:vi.fn(async()=>({signature:"sig",key:"key"}))} as unknown as WalletSession;}
it("retains an expired proof marker across repeated retries instead of falling back to base",async()=>{vi.useFakeTimers();const session=wallet("addr1expired-proof");api.challenge.mockResolvedValue({address:"address",message:"proof",challengeId:"id"});api.verify.mockResolvedValue({sessionToken:"token",expiresAt:new Date(Date.now()+1000).toISOString()});await verifyLoyalty(session);expect(loyaltyToken(session)).toBe("token");vi.advanceTimersByTime(1001);expect(()=>loyaltyToken(session)).toThrow("expired");expect(()=>loyaltyToken(session)).toThrow("expired");expect(()=>loyaltyToken(session)).toThrow("expired");});
it("does not open a signature prompt when identity changes during challenge fetch",async()=>{const session=wallet("addr1challenge-old");let resolve!:(value:unknown)=>void;let current=true;api.challenge.mockImplementationOnce(()=>new Promise(done=>{resolve=done;}));const result=verifyLoyalty(session,()=>current);current=false;resolve({address:"old-address",message:"old proof",challengeId:"id"});await expect(result).rejects.toThrow("wallet changed");expect(session.signLoyaltyData).not.toHaveBeenCalled();expect(api.verify).not.toHaveBeenCalled();});
it("does not save proof returned after the wallet changes",async()=>{const session=wallet("addr1verify-old");api.challenge.mockResolvedValue({address:"address",message:"proof",challengeId:"id"});let current=true;api.verify.mockImplementationOnce(async()=>{current=false;return {sessionToken:"stale",expiresAt:new Date(Date.now()+60000).toISOString()};});await expect(verifyLoyalty(session,()=>current)).rejects.toThrow("wallet changed");expect(loyaltyToken(session)).toBeUndefined();});

it("uses base fees only after explicit proof removal and restores proof after reverification",async()=>{
 vi.useFakeTimers();const session=wallet("addr1-explicit-base");api.challenge.mockResolvedValue({address:"address",message:"proof",challengeId:"id"});api.verify.mockImplementation(async()=>({sessionToken:"restored-token",expiresAt:new Date(Date.now()+1000).toISOString()}));
 await verifyLoyalty(session);vi.advanceTimersByTime(1001);expect(()=>loyaltyToken(session)).toThrow("expired");expect(()=>loyaltyToken(session)).toThrow("expired");
 forgetLoyaltyProof(session);expect(loyaltyToken(session)).toBeUndefined();await verifyLoyalty(session);expect(loyaltyToken(session)).toBe("restored-token");
});

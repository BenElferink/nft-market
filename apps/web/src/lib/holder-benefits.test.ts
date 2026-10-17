import { afterEach, expect, it, vi } from "vitest";
import type { WalletSession } from "@/components/wallet-session";
import { BAD_FOX_POLICY, clearHolderBenefits, holderWalletFields, requireFreshHolderDiscovery, saveHolderHints, skipHolderBenefits, refreshWalletBenefits } from "./holder-benefits";
const session = {address:"addr1holder-hints",stakeAddress:"stake1u80fcwkvn0cdy2zn8hlw7vf4v4sq4q23khj4z39wtvflr5cmyn8n7",networkId:1} as WalletSession;
const hints = [{outRef:{txHash:"aa".repeat(32),index:0},unit:BAD_FOX_POLICY+"01",address:"addr1nft"}];
afterEach(()=>{clearHolderBenefits();vi.useRealTimers();});
it("expires discovery for signing while keeping only hints for fresh server resolution",()=>{vi.useFakeTimers();saveHolderHints(session,hints);expect(()=>requireFreshHolderDiscovery(session)).not.toThrow();vi.advanceTimersByTime(60_001);expect(()=>requireFreshHolderDiscovery(session)).toThrow("Holder discovery expired");expect(holderWalletFields(session)).toEqual({holderHints:[{outRef:hints[0].outRef,unit:hints[0].unit}]});skipHolderBenefits(session);expect(()=>requireFreshHolderDiscovery(session)).not.toThrow();expect(holderWalletFields(session)).toEqual({holderOptOut:true});});
it("isolates hints by wallet and network and discards them after confirmed wallet actions",()=>{saveHolderHints(session,hints);expect(holderWalletFields({...session,address:"addr1other"})).toEqual({});expect(holderWalletFields({...session,networkId:0})).toEqual({});refreshWalletBenefits(session);expect(holderWalletFields(session)).toEqual({holderHints:[{outRef:hints[0].outRef,unit:hints[0].unit}]});expect(()=>requireFreshHolderDiscovery(session)).toThrow();});
it("omits stale payment-only hints without a quote failure or changing stake-holder selection", () => {
  vi.useFakeTimers();
  const payment = {...session,stakeAddress:null};
  saveHolderHints(session,hints); saveHolderHints(payment,hints);
  vi.advanceTimersByTime(60_001);
  expect(holderWalletFields(payment)).toEqual({});
  expect(() => requireFreshHolderDiscovery(payment)).not.toThrow();
  expect(holderWalletFields(session)).toHaveProperty("holderHints");
  expect(() => requireFreshHolderDiscovery(session)).toThrow("Holder discovery expired");
  skipHolderBenefits(payment); expect(holderWalletFields(payment)).toEqual({holderOptOut:true});
});

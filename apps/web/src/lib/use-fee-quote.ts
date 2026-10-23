"use client";
import { useEffect, useState } from "react";
import { applyFeeQuote, intentHasForeignOrders } from "@aggro/tx";
import type { TxIntent } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";
import { publicAPI } from "./public-api";
import { BENEFITS_CHANGED, ensureFreshHolderDiscovery } from "./holder-benefits";
import { loyaltyKey, loyaltyToken, loyaltyWallet } from "./loyalty";
import { walletSessionKey } from "./wallet-session-key";
import { assertPreparedOrderReview } from "./order-review";
function needsPreparation(intent: TxIntent): boolean {
  return intentHasForeignOrders(intent) || intent.build?.action === "list" && intent.build.items.some(item => item.sourceUtxo);
}
export function useFeeQuote(intent: TxIntent | null, enabled: boolean) {
  const session = useWalletSession();
  const discoverHolderHints = session.discoverHolderHints;
  const serialized = JSON.stringify(intent);
  const identity = JSON.stringify({address:session.address,stakeAddress:session.stakeAddress,networkId:session.networkId,addresses:session.address ? [...new Set([session.address, ...session.addresses])] : []});
  const [revision,setRevision] = useState(0);
  useEffect(() => { const refresh = () => setRevision(value => value + 1); window.addEventListener(BENEFITS_CHANGED, refresh); return () => window.removeEventListener(BENEFITS_CHANGED, refresh); }, []);
  const scope = JSON.stringify([loyaltyKey(session),walletSessionKey(session),serialized]);
  const [opening,setOpening] = useState({enabled,scope,epoch:0});
  if (opening.enabled !== enabled || opening.scope !== scope) setOpening({enabled,scope,epoch:opening.epoch+1});
  const key = JSON.stringify([scope, revision, opening.epoch]);
  const required = Boolean(enabled && intent?.build && session.isConnected && (intent.aggroService || intentHasForeignOrders(intent)));
  const needsWallet = Boolean(enabled && intent?.build && intentHasForeignOrders(intent) && !session.isConnected);
  const [result, setResult] = useState<{key:string;intent?:TxIntent;error?:string;errorStage?:"terms"|"quote"}>({key:""});
  useEffect(() => {
    if (!required) return;
    const draft = JSON.parse(serialized) as TxIntent;
    const snapshot = { ...JSON.parse(identity), discoverHolderHints } as typeof session;
    let cancelled = false;
    const controller = new AbortController();
    let expiry: ReturnType<typeof setTimeout> | undefined;
    let stage: "terms" | "quote" = needsPreparation(draft) ? "terms" : "quote";
    Promise.resolve().then(async () => {
      if (snapshot.addresses.length > 200 || snapshot.addresses.some(address => address.length > 200)) throw new Error("Wallet addresses exceed the transaction review limit. Reconnect and try again.");
      const wallet = loyaltyWallet(snapshot);
      // Resolve exact live recipients, escrow contributions and protocol minima
      // before the user reviews either a charged or service-free venue action.
      const prepared = needsPreparation(draft)
        ? await publicAPI.prepareTransaction({ body: { intent: draft, wallet }, signal: controller.signal })
        : draft;
      assertPreparedOrderReview(draft, prepared, wallet.changeAddress);
      if (!prepared.aggroService) {
        if (!cancelled) setResult({ key, intent: prepared });
        return;
      }
      stage = "quote";
      await ensureFreshHolderDiscovery(snapshot, controller.signal);
      const quote = await publicAPI.loyaltyQuote({ body: { wallet, sessionToken: loyaltyToken(snapshot), intent: prepared }, signal: controller.signal });
      if (!cancelled) {
        setResult({ key, intent: applyFeeQuote(prepared, quote) });
        expiry = setTimeout(() => setResult({ key, error: "Your service fee quote expired. Refresh and review again.", errorStage: "quote" }), Math.max(0, Date.parse(quote.expiresAt) - Date.now()));
      }
    }).catch(error => { if (!cancelled) setResult({ key, error: error instanceof Error ? error.message : "Your transaction terms could not be verified.", errorStage: stage }); });
    return()=>{cancelled=true;controller.abort();clearTimeout(expiry);};
  },[key,serialized,identity,required,discoverHolderHints]);
  return {refresh:()=>setRevision(value=>value+1),intent:required?(result.key===key?result.intent:null):intent,error:required&&result.key===key?result.error:undefined,errorStage:required&&result.key===key?result.errorStage:undefined,needsWallet,loading:required&&(result.key!==key||!result.intent&&!result.error)};
}

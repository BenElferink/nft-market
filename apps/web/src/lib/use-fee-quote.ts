"use client";
import { useEffect, useState } from "react";
import { applyFeeQuote } from "@aggro/tx";
import type { TxIntent } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";
import { publicAPI } from "./public-api";
import { loyaltyKey, loyaltyToken, loyaltyWallet } from "./loyalty";
export function useFeeQuote(intent: TxIntent | null, enabled: boolean) {
  const session = useWalletSession();
  const serialized = JSON.stringify(intent);
  const identity = JSON.stringify({address:session.address,stakeAddress:session.stakeAddress,networkId:session.networkId,addresses:session.address ? [session.address] : []});
  const [revision,setRevision] = useState(0);
  const scope = JSON.stringify([loyaltyKey(session),serialized]);
  const [opening,setOpening] = useState({enabled,scope,epoch:0});
  if (opening.enabled !== enabled || opening.scope !== scope) setOpening({enabled,scope,epoch:opening.epoch+1});
  const key = JSON.stringify([scope, revision, opening.epoch]);
  const required = Boolean(enabled && intent?.build && intent.aggroService && session.isConnected);
  const [result, setResult] = useState<{key:string;intent?:TxIntent;error?:string}>({key:""});
  useEffect(() => {
    if (!required) return;
    const draft = JSON.parse(serialized) as TxIntent;
    const snapshot = JSON.parse(identity) as typeof session;
    let cancelled = false;
    Promise.resolve().then(() => publicAPI.loyaltyQuote({body:{wallet:loyaltyWallet(snapshot),sessionToken:loyaltyToken(snapshot),intent:draft}}))
      .then(quote => {if(!cancelled)setResult({key,intent:applyFeeQuote(draft,quote)});})
      .catch(error => {if(!cancelled)setResult({key,error:error instanceof Error?error.message:"Your service fee could not be verified."});});
    return()=>{cancelled=true;};
  },[key,serialized,identity,required]);
  return {refresh:()=>setRevision(value=>value+1),intent:required?(result.key===key?result.intent:null):intent,error:required&&result.key===key?result.error:undefined,loading:required&&(result.key!==key||!result.intent&&!result.error)};
}

import type { Listing } from "@aggro/types";
import { decodeCnftOrder, type CnftSource } from "./cnft-protocol.ts";

/** Original CloseInfo is display metadata, reauthenticated for every exit. */
export function cnftDirectCloseState(source:CnftSource):Listing["cnftClose"]{
 const close=decodeCnftOrder(source).direct?.close;if(!close)return undefined;
 return{...(close.timeout==null?{}:{timeout:close.timeout.toString()}),...(close.emergencyKey?{emergencyKey:close.emergencyKey}:{}),requiredValue:{lovelace:close.value.lovelace.toString(),assets:[...close.value.assets].sort((a,b)=>a.unit.localeCompare(b.unit))}};
}
export const cnftDirectCloseKey=(state:Listing["cnftClose"])=>state?JSON.stringify([state.timeout??null,state.emergencyKey??null,state.requiredValue.lovelace,[...(state.requiredValue.assets??[])].sort((a,b)=>a.unit.localeCompare(b.unit))]):null;

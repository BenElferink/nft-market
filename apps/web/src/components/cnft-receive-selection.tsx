"use client";
import { useId } from "react";
import { displayAssetName, type MarketOrderManifest } from "@aggro/types";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";

type Asset = {unit:string;quantity:string};
export function cnftReceiveSelectionReady(order: MarketOrderManifest, value: readonly Asset[], allowEmpty: boolean): boolean {
  if ((!allowEmpty && value.length === 0) || value.length > 64 || new Set(value.map(a=>a.unit)).size !== value.length) return false;
  return value.every(a => /^[1-9][0-9]{0,19}$/.test(a.quantity) && !isAggroFeeReceiptUnit(a.unit) && order.offered.some(s => s.unit===a.unit && BigInt(a.quantity)<=BigInt(s.quantity)));
}
export function CnftReceiveSelection({ order, value, onChange, disabled=false }: {order:MarketOrderManifest;value:Asset[];onChange:(value:Asset[])=>void;disabled?:boolean}) {
  const id=useId();
  return <fieldset className="min-w-0 space-y-2" disabled={disabled}><legend className="text-sm font-medium">Choose exact source assets to receive</legend>
    {order.offered.filter(a=>!isAggroFeeReceiptUnit(a.unit)).map((asset,index)=>{
      const selected=value.find(a=>a.unit===asset.unit),quantityId=`${id}-${index}`;
      return <div key={asset.unit} className="min-w-0 space-y-1 rounded-lg border border-border p-3">
        <label className="flex min-w-0 items-start gap-2 text-sm"><input type="checkbox" className="mt-1 shrink-0" checked={selected!==undefined} onChange={event=>onChange(event.target.checked?[...value,{unit:asset.unit,quantity:asset.quantity}].sort((a,b)=>a.unit.localeCompare(b.unit)):value.filter(a=>a.unit!==asset.unit))}/><span className="min-w-0 break-all">{displayAssetName(asset.unit.slice(56),"Empty asset name")} · up to {asset.quantity} raw units<span className="block text-xs text-muted">{asset.unit}</span></span></label>
        {selected ? <div className="space-y-1"><label htmlFor={quantityId} className="block text-xs">Raw quantity to receive</label><input id={quantityId} className="w-full min-w-0 rounded-md border border-border bg-background p-2 text-sm tabular" type="text" inputMode="numeric" value={selected.quantity} onChange={event=>onChange(value.map(a=>a.unit===asset.unit?{...a,quantity:event.target.value}:a))}/></div> : null}
      </div>;
    })}
    <p className="text-xs text-muted">Every unselected source unit returns to the maker. Fixed recipient obligations apply in full, including when you receive only part of the source.</p>
  </fieldset>;
}

"use client";

import { useId } from "react";
import { displayAssetName, type MarketOrderManifest, type MarketPaymentSelection } from "@aggro/types";

const unitPattern = /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/;
const key = (index: number, policy: string) => `${index}:${policy}`;
const aggregateMax = 256n * 0xffffffffffffffffn;
function rawAmount(raw: string): bigint | undefined {
  if (!/^[1-9][0-9]{0,23}$/.test(raw)) return undefined;
  const value = BigInt(raw);
  return value <= aggregateMax ? value : undefined;
}

export function marketPaymentSelectionReady(order: MarketOrderManifest, selected: readonly MarketPaymentSelection[], held: ReadonlySet<string>): boolean {
  const rows = order.obligations.flatMap(p => (p.wildcards ?? []).map(w => [key(p.payoutIndex, w.policyId), rawAmount(w.quantity)] as const));
  const wanted = new Map(rows);
  if (wanted.size !== rows.length || rows.some(([, amount]) => amount === undefined)) return false;
  if (wanted.size !== selected.length) return false;
  const seen = new Set<string>();
  for (const row of selected) {
    const id = key(row.payoutIndex, row.policyId), required = wanted.get(id);
    if (required === undefined || seen.has(id) || !row.assets.length) return false;
    seen.add(id);
    const units = new Set<string>();
    let total = 0n;
    for (const a of row.assets) {
      if (!unitPattern.test(a.unit) || a.unit.slice(0, 56) !== row.policyId || !held.has(a.unit) || units.has(a.unit)) return false;
      const amount = rawAmount(a.quantity);
      if (amount === undefined) return false;
      units.add(a.unit); total += amount;
    }
    if (total !== required) return false;
  }
  return true;
}

export function MarketPaymentSelection({ order, held, value, onChange }: { order: MarketOrderManifest; held: ReadonlySet<string>; value: readonly MarketPaymentSelection[]; onChange: (value: MarketPaymentSelection[]) => void }) {
  const prefix = useId();
  const wildcards = order.obligations.flatMap(p => (p.wildcards ?? []).map(w => ({ ...w, payoutIndex: p.payoutIndex, address: p.address })));
  return <div className="min-w-0 basis-full space-y-3">
    {wildcards.map(w => {
      const options = [...held].filter(unit => unitPattern.test(unit) && unit.slice(0, 56) === w.policyId).sort();
      const selection = value.find(row => row.payoutIndex === w.payoutIndex && row.policyId === w.policyId);
      const total = (selection?.assets ?? []).reduce<bigint | undefined>((sum, a) => {
        const amount = rawAmount(a.quantity);
        return sum === undefined || amount === undefined ? undefined : sum + amount;
      }, 0n);
      const statusId = `${prefix}-${w.payoutIndex}-${w.policyId}-status`;
      return <fieldset key={key(w.payoutIndex, w.policyId)} className="min-w-0 space-y-2 rounded-md border border-border p-3">
        <legend className="px-1 text-xs font-medium">Choose {w.quantity} raw units for recipient {w.payoutIndex + 1}</legend>
        <p className="break-all text-xs text-muted">Policy: {w.policyId}<br />Recipient: {w.address}</p>
        <p className="text-xs text-muted">These quantities are additional to every named payment in the order.</p>
        <p id={statusId} aria-live="polite" className="text-xs text-muted">{total === undefined ? "Enter positive whole raw quantities." : `Selected ${total} of ${w.quantity} raw units.`}</p>
        {options.length ? options.map(unit => {
          const id = `${prefix}-${w.payoutIndex}-${unit}`;
          return <div key={unit} className="min-w-0 space-y-1">
            <label htmlFor={id} className="block break-all text-xs">{displayAssetName(unit.slice(56), "Empty asset name")} · Asset name (hex): {unit.slice(56) || "(empty)"}</label>
            <input id={id} aria-describedby={statusId} aria-invalid={total === undefined} aria-label={`Raw quantity of ${unit.slice(56) || "empty name"} under ${w.policyId} for recipient ${w.payoutIndex + 1}`} inputMode="numeric" maxLength={24} autoComplete="off" className="w-full min-w-0 rounded-md border border-border bg-background p-2 text-sm tabular" value={selection?.assets.find(a => a.unit === unit)?.quantity ?? ""} onChange={event => {
              const assets = (selection?.assets ?? []).filter(a => a.unit !== unit && held.has(a.unit));
              if (event.target.value) assets.push({ unit, quantity: event.target.value });
              assets.sort((a,b) => a.unit.localeCompare(b.unit));
              const rest = value.filter(row => row.payoutIndex !== w.payoutIndex || row.policyId !== w.policyId).map(row => ({ ...row, assets: row.assets.filter(a => held.has(a.unit)) }));
              if (assets.length) rest.push({ payoutIndex: w.payoutIndex, policyId: w.policyId, assets });
              onChange(rest.sort((a,b) => a.payoutIndex - b.payoutIndex || a.policyId.localeCompare(b.policyId)));
            }} />
          </div>;
        }) : <p className="text-xs text-muted">This wallet has no token under the required policy.</p>}
      </fieldset>;
    })}
  </div>;
}

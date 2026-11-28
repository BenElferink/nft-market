import type { AssetTrait } from "@aggro/types";
import { metadataHref, traitRows, type TraitRow } from "@/lib/trait-display";
import { FullValue } from "@/components/full-value";

export function AssetTraits({
  description,
  traits,
  policyId,
}: {
  description?: string;
  traits?: AssetTrait[];
  policyId?: string;
}) {
  const shown = traitRows(traits);
  const fallback: TraitRow[] = policyId ? [{ key: "Policy", label: "Policy", value: policyId, display: `${policyId.slice(0, 8)}…` }] : [];
  const rows = shown.length ? shown : fallback;

  return (
    <section data-testid="asset-traits" className="space-y-4">
      <div>
        <h2 className="text-sm font-semibold tracking-tight">On-chain metadata</h2>
        {description?.trim() ? <p className="mt-1 text-sm text-muted">{description.trim()}</p> : null}
      </div>
      {rows.length > 0 ? (
        <div className="grid grid-cols-2 gap-2">
          {rows.map((row) => (
            <div key={JSON.stringify([row.key, row.value])} className="surface-inset min-w-0 px-3 py-2.5">
              <p title={row.key} className="truncate text-[11px] font-semibold uppercase tracking-[0.12em] text-muted">{row.label}</p>
              <div className="mt-0.5 text-sm font-medium">
                <FullValue value={row.value} display={row.display} copyLabel={`Copy ${row.label}`} href={metadataHref(row.value)} external fill />
              </div>
            </div>
          ))}
        </div>
      ) : (
        <p className="text-sm text-muted">No on-chain attributes for this asset.</p>
      )}
    </section>
  );
}

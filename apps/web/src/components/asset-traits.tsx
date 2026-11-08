import type { AssetTrait } from "@aggro/types";

export function AssetTraits({
  description,
  traits,
  policyId,
}: {
  description?: string;
  traits?: AssetTrait[];
  policyId?: string;
}) {
  const rows = traits?.length
    ? traits
    : policyId
      ? [{ trait: "Policy", value: `${policyId.slice(0, 8)}…` }]
      : [];

  return (
    <section data-testid="asset-traits" className="space-y-4">
      <div>
        <h2 className="text-sm font-semibold tracking-tight">On-chain metadata</h2>
        {description ? <p className="mt-1 text-sm text-muted">{description}</p> : null}
      </div>
      {rows.length > 0 ? (
        <div className="grid grid-cols-2 gap-2">
          {rows.map((row) => (
            <div key={JSON.stringify([row.trait, row.value])} className="surface-inset min-w-0 px-3 py-2.5">
              <p title={row.trait} className="truncate text-[11px] font-semibold uppercase tracking-[0.12em] text-muted">{row.trait}</p>
              <p title={row.value} className="mt-0.5 truncate text-sm font-medium">{row.value}</p>
            </div>
          ))}
        </div>
      ) : (
        <p className="text-sm text-muted">No on-chain attributes for this asset.</p>
      )}
    </section>
  );
}

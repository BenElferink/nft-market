export function StatMeter({
  label,
  ratio,
  tone = "accent",
}: {
  label: string;
  ratio: number;
  tone?: "accent" | "up" | "down";
}) {
  const pct = Number.isFinite(ratio) ? Math.max(0, Math.min(100, Math.round(ratio * 100))) : 0;
  const fill = tone === "up" ? "bg-up" : tone === "down" ? "bg-down" : "bg-accent";
  return (
    <div className="min-w-[6.5rem]">
      <div className="mb-1 flex justify-between text-[10px] font-semibold uppercase tracking-[0.12em] text-muted">
        <span>{label}</span>
        <span>{pct}%</span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-border">
        <div className={`h-full ${fill}`} style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

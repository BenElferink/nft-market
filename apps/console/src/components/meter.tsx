export function Meter({
  label,
  valueText,
  fraction,
}: {
  label: string;
  valueText: string;
  fraction: number | null;
}) {
  const known = fraction != null;
  const width = known ? Math.max(0, Math.min(100, fraction * 100)) : 0;
  return (
    <div className="meter-block">
      <div className="meter-label">
        <span>{label}</span>
        <span>{valueText}</span>
      </div>
      <div
        className={known ? "meter" : "meter unknown"}
        role="progressbar"
        aria-label={label}
        aria-valuemin={known ? 0 : undefined}
        aria-valuemax={known ? 100 : undefined}
        aria-valuenow={known ? Math.round(fraction * 100) : undefined}
        aria-valuetext={valueText}
      >
        {known ? <span style={{ width: `${width}%` }} /> : null}
      </div>
    </div>
  );
}

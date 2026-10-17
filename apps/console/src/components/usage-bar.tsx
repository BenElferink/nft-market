import { formatPercent } from "@/lib/format";
import { usageFraction } from "@/lib/coverage";
import { Meter } from "@/components/meter";

export function UsageBar({
  label,
  used,
  request,
  format,
  covered,
}: {
  label: string;
  used: number | null;
  request: number | null;
  format: (value: number | null) => string;
  covered: boolean;
}) {
  const measured = covered ? used : null;
  const fraction = usageFraction(measured, request);
  const figures = `${format(measured)} used, ${format(request)} requested`;
  const valueText = !covered ? `Partial · ${figures}` : fraction == null ? figures : `${formatPercent(fraction)} · ${figures}`;
  return <Meter label={label} fraction={fraction} valueText={valueText} />;
}

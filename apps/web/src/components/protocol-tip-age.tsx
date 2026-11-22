"use client";

import { useLiveText } from "@/lib/live-clock";
import { formatObservedAge } from "@/lib/protocol";

export function TipAge({ observedAt }: { observedAt: string | null | undefined }) {
  const age = useLiveText(now => formatObservedAge(observedAt, now));
  return age ? <span className="tabular text-xs text-muted" data-testid="tip-age">{age}</span> : null;
}

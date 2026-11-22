"use client";

import { formatAgo } from "@aggro/tx";
import type { ActivityEvent } from "@/lib/catalog-types";
import { useLiveText } from "@/lib/live-clock";

export function TimeAgo({ at }: { at: number }) {
  return useLiveText(now => formatAgo(at, now));
}

/** The API's `ago` is frozen at response time, so it is only a fallback for an unusable timestamp. */
export function EventAgo({ event }: { event: Pick<ActivityEvent, "at" | "ago"> }) {
  const at = new Date(event.at).getTime();
  return at > 0 ? <TimeAgo at={at} /> : event.ago;
}

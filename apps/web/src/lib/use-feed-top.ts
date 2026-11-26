"use client";

import { useEffect, useRef } from "react";

/**
 * A changed filter starts a new list: bring its top back into view rather than leave the page mid-list.
 * Attach the returned ref to the element that wraps the feed.
 */
export function useFeedTopOnChange(queryKey: string) {
  const top = useRef<HTMLDivElement>(null);
  const shown = useRef(queryKey);
  useEffect(() => {
    if (shown.current === queryKey) return;
    shown.current = queryKey;
    const node = top.current;
    if (node && node.getBoundingClientRect().top < 0) node.scrollIntoView({ block: "start" });
  }, [queryKey]);
  return top;
}
